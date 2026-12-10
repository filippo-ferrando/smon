package cast

import (
	"bufio"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"testing"
)

// A scripted sink walks the source through M1..M7 and tears down.
func TestWFDHandshake(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var got wfdParams
	stopped := false
	res := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			res <- err
			return
		}
		res <- runWFD(c, wfdOpts{W: 1920, H: 1080, FPS: 30, Audio: true, UIBC: []string{"Keyboard", "Mouse", "SingleTouch", "MultiTouch"}}, func(p wfdParams) (func(), <-chan error, error) {
			got = p
			return func() { stopped = true }, make(chan error), nil
		})
	}()

	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	r := textproto.NewReader(bufio.NewReader(c))
	expect := func(method string) *rtspMsg {
		t.Helper()
		m, err := readRTSP(r)
		if err != nil || !strings.HasPrefix(m.first, method+" ") {
			t.Fatalf("want %s, got %+v err=%v", method, m, err)
		}
		return m
	}
	ok := func(m *rtspMsg, body string) {
		fmt.Fprintf(c, "RTSP/1.0 200 OK\r\nCSeq: %s\r\nContent-Length: %d\r\n\r\n%s", m.hdr.Get("CSeq"), len(body), body)
	}
	cseq := 100
	send := func(method, body string) {
		cseq++
		fmt.Fprintf(c, "%s rtsp://x/wfd1.0 RTSP/1.0\r\nCSeq: %d\r\nContent-Length: %d\r\n\r\n%s", method, cseq, len(body), body)
	}
	answer := func(want string) {
		t.Helper()
		m, err := readRTSP(r)
		if err != nil || !m.isResponse() || !strings.Contains(m.first, "200") {
			t.Fatalf("want 200 for %s, got %+v err=%v", want, m, err)
		}
	}

	ok(expect("OPTIONS"), "") // M1
	send("OPTIONS", "")       // M2
	answer("M2")
	ok(expect("GET_PARAMETER"), "wfd_audio_codecs: LPCM 00000002 00, AAC 00000001 00\r\n"+ // M3
		"wfd_video_formats: 40 00 02 10 0001FFFF 1FFFFFFF 00000FFF 00 0000 0000 11 none none, 01 08 0001FFFF 1FFFFFFF 00000FFF 00 0000 0000 11 none none\r\n"+
		"wfd_client_rtp_ports: RTP/AVP/UDP;unicast 19000 0 mode=play\r\n"+
		"wfd_uibc_capability: input_category_list=GENERIC;generic_cap_list=Mouse, SingleTouch;hidc_cap_list=none;port=none\r\n")
	m4 := expect("SET_PARAMETER")
	if !strings.Contains(m4.body, "generic_cap_list=Mouse, SingleTouch;hidc_cap_list=none;port=7239") || !strings.Contains(m4.body, "wfd_uibc_setting: enable") {
		t.Fatalf("no UIBC in M4: %q", m4.body)
	}
	if !strings.Contains(m4.body, "wfd_video_formats: 38 00 01 04 00000080 00000000") || !strings.Contains(m4.body, "AAC 00000001 00") ||
		!strings.Contains(m4.body, "wfd_content_protection: none") {
		t.Fatalf("bad M4 body: %q", m4.body)
	}
	ok(m4, "")
	if m5 := expect("SET_PARAMETER"); !strings.Contains(m5.body, "wfd_trigger_method: SETUP") {
		t.Fatalf("bad M5: %q", m5.body)
	} else {
		ok(m5, "")
	}
	send("SETUP", "")
	answer("M6")
	send("PLAY", "")
	answer("M7")
	send("SET_PARAMETER", "wfd_idr_request\r\n")
	answer("IDR")
	send("TEARDOWN", "")
	answer("TEARDOWN")

	if err := <-res; err != nil {
		t.Fatal(err)
	}
	if got.W != 1920 || got.H != 1080 || got.FPS != 30 || !got.Audio || got.Port != 19000 ||
		strings.Join(got.UIBC, ",") != "Mouse,SingleTouch" || !stopped {
		t.Fatalf("params %+v stopped=%v", got, stopped)
	}
}

// The mode follows the wanted size within what the sink lists.
func TestParseSinkCaps(t *testing.T) {
	caps := func(level, cea, vesa, maxh, maxv string) string {
		return "wfd_client_rtp_ports: RTP/AVP/UDP;unicast 19000 19001 mode=play\r\n" +
			"wfd_video_formats: 00 00 01 " + level + " " + cea + " " + vesa + " 00000000 00 0000 0000 00 " + maxh + " " + maxv + "\r\n"
	}
	for _, tc := range []struct {
		name, body string
		want       wfdOpts
		w, h, fps  int
		video      string
	}{
		{"1080p30", caps("10", "000001FF", "00000000", "none", "none"), wfdOpts{W: 1920, H: 1080, FPS: 30}, 1920, 1080, 30, "38 00 01 04 00000080 00000000"},
		{"1080p60", caps("10", "000001FF", "00000000", "none", "none"), wfdOpts{W: 1920, H: 1080, FPS: 60}, 1920, 1080, 60, "40 00 01 10 00000100 00000000"},
		{"level too low for 1080p", caps("02", "000001FF", "00000000", "none", "none"), wfdOpts{W: 1920, H: 1080, FPS: 30}, 1280, 720, 30, "28 00 01 01 00000020"},
		{"1200p over VESA", caps("20", "000001FF", "30000000", "none", "none"), wfdOpts{W: 1920, H: 1200, FPS: 30}, 1920, 1200, 30, "E1 00 01 20 00000000 10000000"},
		{"max-vres caps it", caps("20", "000001FF", "30000000", "0780", "0438"), wfdOpts{W: 1920, H: 1200, FPS: 30}, 1920, 1080, 30, "38 00 01 04 00000080"},
		{"small", caps("10", "000001FF", "00000000", "none", "none"), wfdOpts{W: 640, H: 480, FPS: 30}, 640, 480, 60, "00 00 01 01 00000001"},
		{"nothing listed: forced", caps("10", "00000000", "00000000", "none", "none"), wfdOpts{W: 1920, H: 1080, FPS: 30}, 1920, 1080, 30, "38 00 01 04 00000080"},
	} {
		p, video, err := parseSinkCaps(tc.body, tc.want)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if p.W != tc.w || p.H != tc.h || p.FPS != tc.fps || p.RTCP != 19001 || !strings.HasPrefix(video, tc.video) {
			t.Errorf("%s: got %dx%d@%d rtcp=%d %q", tc.name, p.W, p.H, p.FPS, p.RTCP, video)
		}
	}
}

func TestWFDHelpers(t *testing.T) {
	if sink, port := wfdSink([]byte{0x00, 0x00, 0x06, 0x00, 0x11, 0x1c, 0x48, 0x00, 0xc8}); !sink || port != 7240 {
		t.Errorf("wfdSink: %v %d", sink, port)
	}
	if sink, _ := wfdSink([]byte{0x00, 0x00, 0x06, 0x00, 0x10, 0x1c, 0x44, 0x00, 0xc8}); sink {
		t.Error("a source counted as a sink")
	}
	if n := setupPort("RTP/AVP/UDP;unicast;client_port=19004-19005"); n != 19004 {
		t.Errorf("setupPort: %d", n)
	}
	if n := sourcePort(wfdParams{Port: 19002, RTCP: 19003}); n != 19004 {
		t.Errorf("sourcePort: %d", n)
	}
	if q := quirksFor("[TV] LG webOS TV"); q.maxGOP != 30 {
		t.Errorf("LG quirks: %+v", q)
	}
	r := textproto.NewReader(bufio.NewReader(strings.NewReader("RTSP/1.0 200 OK\r\nContent-Length: 2\r\nContent-Length: 2\r\n\r\nok")))
	if m, err := readRTSP(r); err != nil || m.body != "ok" {
		t.Errorf("duplicate Content-Length: %v", err)
	}
	r = textproto.NewReader(bufio.NewReader(strings.NewReader("RTSP/1.0 200 OK\r\nContent-Length: 2\r\nContent-Length: 3\r\n\r\nok!")))
	if _, err := readRTSP(r); err == nil {
		t.Error("conflicting Content-Length accepted")
	}
}
