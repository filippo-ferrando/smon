package cast

// Wi-Fi Display (Miracast) source-side RTSP, M1..M7 plus keepalive.
// The sink connects to us on TCP 7236; we drive the capability exchange.

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"smon/internal/logx"
)

// wfdParams is the stream format negotiated with a sink.
type wfdParams struct {
	W, H, FPS int
	Audio     bool     // AAC 48kHz stereo
	Port      int      // sink RTP port
	RTCP      int      // sink RTCP port, 0 if none
	UIBC      []string // the generic input types the sink sends back; nil: no UIBC
}

// wfdOpts is what the source asks for: the wanted size, and its quirks.
type wfdOpts struct {
	W, H, FPS   int      // the size smon would like to send
	Audio       bool     // offer AAC
	NoKeepalive bool     // never send M16 (Microsoft adapters answer it with TEARDOWN)
	UIBC        []string // the generic input types smon can play (uibcInput.caps); nil: no UIBC
}

// wfdMode is one entry of the WFD CEA or VESA resolution tables.
type wfdMode struct {
	W, H, FPS int
	vesa      bool  // VESA table, else CEA
	bit       uint  // index in its table
	level     uint8 // lowest H.264 level bit that carries it
}

var (
	mode480p60  = wfdMode{640, 480, 60, false, 0, 0x01}
	mode720p30  = wfdMode{1280, 720, 30, false, 5, 0x01}  // 3.1, mandatory for every sink
	mode720p60  = wfdMode{1280, 720, 60, false, 6, 0x02}  // 3.2
	mode1080p30 = wfdMode{1920, 1080, 30, false, 7, 0x04} // 4
	mode1080p60 = wfdMode{1920, 1080, 60, false, 8, 0x10} // 4.2
	mode1200p30 = wfdMode{1920, 1200, 30, true, 28, 0x20} // 5
	mode1200p60 = wfdMode{1920, 1200, 60, true, 29, 0x20} // 5
)

// native is the wfd_video_formats native-resolution byte for the mode.
func (m wfdMode) native() uint8 {
	if m.vesa {
		return uint8(m.bit<<3 | 1)
	}
	return uint8(m.bit << 3)
}

// preferred lists the modes to try for a wanted size, best first; the
// sink's support filters it.
func preferred(w, h, fps int) []wfdMode {
	sixty := fps > 30
	pair := func(p30, p60 wfdMode) []wfdMode {
		if sixty {
			return []wfdMode{p60, p30}
		}
		return []wfdMode{p30, p60}
	}
	switch {
	case w >= 1920 && h > 1080:
		return append(append(pair(mode1200p30, mode1200p60), pair(mode1080p30, mode1080p60)...), pair(mode720p30, mode720p60)...)
	case h <= 480:
		return []wfdMode{mode480p60, mode720p30}
	case h <= 720:
		return append(pair(mode720p30, mode720p60), mode480p60)
	case sixty:
		return []wfdMode{mode1080p60, mode1080p30, mode720p60, mode720p30}
	default:
		return []wfdMode{mode1080p30, mode720p30, mode1080p60, mode720p60}
	}
}

// wfdConn multiplexes our requests (matched by CSeq) and the sink's requests.
type wfdConn struct {
	c       net.Conn
	wmu     sync.Mutex
	cseq    int
	mu      sync.Mutex
	pending map[string]chan *rtspMsg
	reqs    chan *rtspMsg
	err     error
	closed  chan struct{}
}

func (w *wfdConn) write(s string) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	_ = w.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := io.WriteString(w.c, s)
	return err
}

// request sends one RTSP request and waits for its 200 answer.
func (w *wfdConn) request(method, uri, extra, body string) (*rtspMsg, error) {
	w.mu.Lock()
	w.cseq++
	cseq := strconv.Itoa(w.cseq)
	ch := make(chan *rtspMsg, 1)
	w.pending[cseq] = ch
	w.mu.Unlock()

	msg := fmt.Sprintf("%s %s RTSP/1.0\r\nCSeq: %s\r\n%s", method, uri, cseq, extra)
	if body != "" {
		msg += fmt.Sprintf("Content-Type: text/parameters\r\nContent-Length: %d\r\n", len(body))
	}
	if err := w.write(msg + "\r\n" + body); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if !strings.Contains(m.first, " 200") {
			return m, fmt.Errorf("%s: sink answered %q", method, m.first)
		}
		return m, nil
	case <-w.closed:
		return nil, w.err
	case <-time.After(10 * time.Second):
		return nil, fmt.Errorf("%s: no answer from sink", method)
	}
}

// reply answers a sink request with 200 OK and the extra headers.
func (w *wfdConn) reply(req *rtspMsg, extra string) error {
	return w.write(fmt.Sprintf("RTSP/1.0 200 OK\r\nCSeq: %s\r\n%s\r\n", req.hdr.Get("CSeq"), extra))
}

// readLoop routes responses to their waiting request and queues the sink's
// own requests, until the connection fails.
func (w *wfdConn) readLoop() {
	r := textproto.NewReader(bufio.NewReader(w.c))
	for {
		m, err := readRTSP(r)
		if err != nil {
			w.err = err
			close(w.closed)
			return
		}
		if m.isResponse() {
			w.mu.Lock()
			ch := w.pending[m.hdr.Get("CSeq")]
			delete(w.pending, m.hdr.Get("CSeq"))
			w.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		w.reqs <- m
	}
}

// nextReq waits for a sink request with the given method, answering the
// harmless ones that may arrive in between.
func (w *wfdConn) nextReq(method string) (*rtspMsg, error) {
	timeout := time.After(30 * time.Second)
	for {
		select {
		case m := <-w.reqs:
			if strings.HasPrefix(m.first, method+" ") {
				return m, nil
			}
			if err := w.reply(m, ""); err != nil {
				return nil, err
			}
		case <-w.closed:
			return nil, w.err
		case <-timeout:
			return nil, fmt.Errorf("sink never sent %s", method)
		}
	}
}

// parseSinkCaps picks the stream format from the sink's M3 answer, as close
// to the wanted size as the sink allows. It returns the M4 wfd_video_formats.
func parseSinkCaps(body string, want wfdOpts) (wfdParams, string, error) {
	var p wfdParams
	vals := map[string]string{}
	for l := range strings.SplitSeq(body, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if ok {
			vals[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	// wfd_client_rtp_ports: RTP/AVP/UDP;unicast 19000 0 mode=play
	f := strings.Fields(vals["wfd_client_rtp_ports"])
	if len(f) < 2 {
		return p, "", fmt.Errorf("sink sent no wfd_client_rtp_ports")
	}
	p.Port, _ = strconv.Atoi(f[1])
	if p.Port <= 0 {
		return p, "", fmt.Errorf("bad rtp port %q", f[1])
	}
	if len(f) >= 3 {
		p.RTCP, _ = strconv.Atoi(f[2])
	}

	// wfd_video_formats: <native> <pref> <profile> <level> <cea> <vesa> <hh> <latency> <minslice> <slice> <frc> <maxh> <maxv>[, <profile> ...]
	v := vals["wfd_video_formats"]
	if v == "" || v == "none" {
		return p, "", fmt.Errorf("sink sent no wfd_video_formats")
	}
	var best []string
	var bestLevel uint64
	for i, c := range strings.Split(v, ",") {
		t := strings.Fields(c)
		if i == 0 && len(t) >= 2 {
			t = t[2:] // drop native + preferred-display-mode
		}
		if len(t) < 11 {
			continue
		}
		prof, _ := strconv.ParseUint(t[0], 16, 8)
		lvl, _ := strconv.ParseUint(t[1], 16, 8)
		if prof&0x01 != 0 && (best == nil || lvl > bestLevel) { // constrained baseline
			best, bestLevel = t, lvl
		}
	}
	if best == nil {
		return p, "", fmt.Errorf("sink does not support H.264 constrained baseline: %q", v)
	}
	cea, _ := strconv.ParseUint(best[2], 16, 32)
	vesa, _ := strconv.ParseUint(best[3], 16, 32)
	maxW, maxH := 1<<16, 1<<16
	if n, err := strconv.ParseUint(best[9], 16, 16); err == nil && n > 0 {
		maxW = int(n)
	}
	if n, err := strconv.ParseUint(best[10], 16, 16); err == nil && n > 0 {
		maxH = int(n)
	}
	modes := preferred(want.W, want.H, want.FPS)
	m, found := modes[0], false
	for _, c := range append(modes, mode720p30) {
		mask := cea
		if c.vesa {
			mask = vesa
		}
		if mask&(1<<c.bit) != 0 && c.W <= maxW && c.H <= maxH && uint64(c.level) <= bestLevel {
			m, found = c, true
			break
		}
	}
	if !found { // most sinks take it anyway, as with Windows
		logx.Warnf("miracast", "the sink lists none of smon's modes; sending %dx%d@%d anyway", m.W, m.H, m.FPS)
	}
	p.W, p.H, p.FPS = m.W, m.H, m.FPS
	var ceaBits, vesaBits uint32
	if m.vesa {
		vesaBits = 1 << m.bit
	} else {
		ceaBits = 1 << m.bit
	}
	video := fmt.Sprintf("%02X 00 01 %02X %08X %08X 00000000 %s %s 0000 00 none none", m.native(), m.level, ceaBits, vesaBits, best[5], best[6])

	if v := vals["wfd_uibc_capability"]; len(want.UIBC) > 0 && v != "" && v != "none" {
		p.UIBC = uibcCaps(v, want.UIBC)
	}

	// wfd_audio_codecs: LPCM 00000003 00, AAC 00000001 00
	for a := range strings.SplitSeq(vals["wfd_audio_codecs"], ",") {
		t := strings.Fields(a)
		if len(t) >= 2 && t[0] == "AAC" {
			modes, _ := strconv.ParseUint(t[1], 16, 32)
			p.Audio = modes&1 != 0
		}
	}
	return p, video, nil
}

// wfdURL is the presentation URL every source-side request targets.
const wfdURL = "rtsp://localhost/wfd1.0"

// wfdSession is the RTSP session id we hand the sink.
const wfdSession = "6B8B4567"

// runWFD drives one sink connection until teardown. play starts the stream
// and returns a func that stops it.
func runWFD(c net.Conn, o wfdOpts, play func(wfdParams) (stop func(), done <-chan error, err error)) error {
	w := &wfdConn{c: c, pending: map[string]chan *rtspMsg{}, reqs: make(chan *rtspMsg, 8), closed: make(chan struct{})}
	defer c.Close()
	go w.readLoop()

	p, err := w.negotiate(o)
	if err != nil {
		return err
	}
	logx.OKf("miracast", "streaming %dx%d@%d audio=%v to %s:%d", p.W, p.H, p.FPS, p.Audio, c.RemoteAddr().(*net.TCPAddr).IP, p.Port)
	stop, done, err := play(p)
	if err != nil {
		return err
	}
	logx.Event("cast", map[string]any{"state": "playing", "size": fmt.Sprintf("%dx%d@%d", p.W, p.H, p.FPS)})
	defer stop()
	if len(p.UIBC) > 0 { // some sinks open UIBC only when told again once playing
		time.AfterFunc(1500*time.Millisecond, func() {
			_, _ = w.request("SET_PARAMETER", wfdURL, "Session: "+wfdSession+"\r\n", "wfd_uibc_setting: enable\r\n")
		})
	}
	return w.serve(done, !o.NoKeepalive)
}

// negotiate runs the WFD capability exchange (M1 to M7) and returns the
// stream format both sides agreed on.
func (w *wfdConn) negotiate(o wfdOpts) (wfdParams, error) {
	// M1 + M2: capability handshake.
	if _, err := w.request("OPTIONS", "*", "Require: org.wfa.wfd1.0\r\n", ""); err != nil {
		return wfdParams{}, fmt.Errorf("M1: %w", err)
	}
	m2, err := w.nextReq("OPTIONS")
	if err != nil {
		return wfdParams{}, fmt.Errorf("M2: %w", err)
	}
	if err := w.reply(m2, "Public: org.wfa.wfd1.0, SET_PARAMETER, GET_PARAMETER, SETUP, PLAY, PAUSE, TEARDOWN\r\n"); err != nil {
		return wfdParams{}, fmt.Errorf("M2: %w", err)
	}

	// M3: ask what the sink can do.
	ask := "wfd_content_protection\r\nwfd_client_rtp_ports\r\nwfd_audio_codecs\r\nwfd_video_formats\r\n"
	if len(o.UIBC) > 0 {
		ask += "wfd_uibc_capability\r\n"
	}
	m3, err := w.request("GET_PARAMETER", wfdURL, "", ask)
	if err != nil {
		return wfdParams{}, fmt.Errorf("M3: %w", err)
	}
	p, video, err := parseSinkCaps(m3.body, o)
	if err != nil {
		return wfdParams{}, fmt.Errorf("M3: %w", err)
	}
	if !p.Audio && o.Audio {
		logx.Warnf("miracast", "the sink takes no AAC audio; video only")
	}
	p.Audio = p.Audio && o.Audio
	if len(o.UIBC) > 0 && len(p.UIBC) == 0 {
		logx.Warnf("miracast", "the TV sends no input back (no UIBC with %s): -input and -keyboard do nothing here", strings.Join(o.UIBC, ", "))
	}
	audio := "none"
	if p.Audio {
		audio = "AAC 00000001 00"
	}

	// M4: tell it what we will send. M5: ask it to SETUP.
	local := w.c.LocalAddr().(*net.TCPAddr)
	m4 := fmt.Sprintf("wfd_content_protection: none\r\nwfd_video_formats: %s\r\nwfd_audio_codecs: %s\r\nwfd_presentation_URL: rtsp://%s/wfd1.0/streamid=0 none\r\nwfd_client_rtp_ports: RTP/AVP/UDP;unicast %d %d mode=play\r\n",
		video, audio, local, p.Port, p.RTCP)
	if len(p.UIBC) > 0 { // only what the sink listed: a strict one rejects all of M4 otherwise
		m4 += fmt.Sprintf("wfd_uibc_capability: input_category_list=GENERIC;generic_cap_list=%s;hidc_cap_list=none;port=%d\r\nwfd_uibc_setting: enable\r\n",
			strings.Join(p.UIBC, ", "), uibcPort)
	}
	if _, err := w.request("SET_PARAMETER", wfdURL, "", m4); err != nil {
		return wfdParams{}, fmt.Errorf("M4: %w", err)
	}
	if _, err := w.request("SET_PARAMETER", wfdURL, "", "wfd_trigger_method: SETUP\r\n"); err != nil {
		return wfdParams{}, fmt.Errorf("M5: %w", err)
	}

	// M6 SETUP, M7 PLAY.
	m6, err := w.nextReq("SETUP")
	if err != nil {
		return wfdParams{}, fmt.Errorf("M6: %w", err)
	}
	if port := setupPort(m6.hdr.Get("Transport")); port > 0 {
		p.Port = port // the sink may pick another port than it listed in M3
	}
	src := sourcePort(p)
	if err := w.reply(m6, fmt.Sprintf("Session: %s;timeout=30\r\nTransport: RTP/AVP/UDP;unicast;client_port=%d;server_port=%d-%d\r\n", wfdSession, p.Port, src, src+1)); err != nil {
		return wfdParams{}, fmt.Errorf("M6: %w", err)
	}
	m7, err := w.nextReq("PLAY")
	if err != nil {
		return wfdParams{}, fmt.Errorf("M7: %w", err)
	}
	if err := w.reply(m7, "Session: "+wfdSession+"\r\nRange: npt=now-\r\n"); err != nil {
		return wfdParams{}, fmt.Errorf("M7: %w", err)
	}
	return p, nil
}

// setupPort is the RTP port in a SETUP Transport header
// (client_port=19000 or client_port=19000-19001), or 0.
func setupPort(transport string) int {
	for f := range strings.SplitSeq(transport, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(f), "client_port="); ok {
			n, _ := strconv.Atoi(strings.Split(v, "-")[0])
			return n
		}
	}
	return 0
}

// sourcePort is the even UDP port smon sends RTP from, clear of the sink's.
func sourcePort(p wfdParams) int {
	src := 19002
	for src == p.Port || src == p.RTCP || src+1 == p.Port || src+1 == p.RTCP {
		src += 2
	}
	return src
}

// Keepalive (M16) timing: the first comes early because LG sinks drop the
// connection about 40 s after PLAY; then every 25 s inside the 30 s timeout.
var (
	keepFirst = 20 * time.Second
	keepEvery = 25 * time.Second
)

// serve keeps a playing session alive until the sink tears it down, the
// connection drops, or the stream stops (done).
//
// It sends M16 keepalives if keepalive is set, and answers everything the
// sink sends, including wfd_idr_request (the encoder GOP covers IDR).
func (w *wfdConn) serve(done <-chan error, keepalive bool) error {
	keep := time.NewTimer(keepFirst)
	defer keep.Stop()
	if !keepalive {
		keep.Stop()
	}
	var refused atomic.Bool
	for {
		select {
		case m := <-w.reqs:
			_ = w.reply(m, "") // a dead connection shows up as w.closed
			if strings.HasPrefix(m.first, "TEARDOWN ") || strings.Contains(m.body, "wfd_trigger_method: TEARDOWN") {
				logx.Infof("miracast", "sink tore down the session")
				return nil
			}
		case <-keep.C:
			if refused.Load() {
				continue
			}
			keep.Reset(keepEvery)
			go func() {
				m, err := w.request("GET_PARAMETER", wfdURL, "Session: "+wfdSession+"\r\n", "")
				switch {
				case err == nil:
				case m != nil: // answered, but not 200 (LG): it needs no keepalive
					logx.Infof("miracast", "the sink refuses keepalives; streaming without them")
					refused.Store(true)
				default:
					logx.Warnf("miracast", "keepalive: %v", err)
					_ = w.c.Close()
				}
			}()
		case <-w.closed:
			return fmt.Errorf("sink disconnected: %w", w.err)
		case err := <-done:
			return fmt.Errorf("stream stopped: %v", err) // nil after Stop
		}
	}
}
