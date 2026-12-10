package cast

// DLNA/UPnP media renderers (most smart TVs): smon serves the display as a
// live MPEG-TS over HTTP and tells the TV's AVTransport service to play it.
// TVs buffer such streams, so expect a few seconds of latency.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/logx"
)

// dlnaRenderer is a TV's AVTransport service.
type dlnaRenderer struct {
	Name    string
	Maker   string // the UPnP manufacturer
	Host    string // IP, from the description URL
	Service string // urn:schemas-upnp-org:service:AVTransport:N
	Control string // absolute control URL
}

const ssdpAddr = "239.255.255.250:1900"

// ssdpSearch returns the description URLs of AVTransport services that
// answer within wait.
func ssdpSearch(wait time.Duration) ([]string, error) {
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	dst, _ := net.ResolveUDPAddr("udp4", ssdpAddr)
	msg := []byte("M-SEARCH * HTTP/1.1\r\nHOST: " + ssdpAddr + "\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: urn:schemas-upnp-org:service:AVTransport:1\r\n\r\n")
	for range 2 { // UDP: say it twice
		if _, err := c.WriteTo(msg, dst); err != nil {
			return nil, fmt.Errorf("ssdp: %w", err)
		}
	}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	seen := map[string]bool{}
	var locs []string
	buf := make([]byte, 4096)
	for {
		n, _, err := c.ReadFrom(buf)
		if err != nil {
			return locs, nil // deadline: done listening
		}
		if loc := ssdpLocation(buf[:n]); loc != "" && !seen[loc] {
			seen[loc] = true
			locs = append(locs, loc)
		}
	}
}

// ssdpLocation is the LOCATION of an SSDP search reply, or "".
func ssdpLocation(b []byte) string {
	r, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(b)), nil)
	if err != nil {
		return ""
	}
	return r.Header.Get("Location")
}

// upnpDevice is the part of a UPnP device description smon reads. Devices
// nest, and the AVTransport service may sit in an embedded one.
type upnpDevice struct {
	Name     string `xml:"friendlyName"`
	Maker    string `xml:"manufacturer"`
	Services []struct {
		Type    string `xml:"serviceType"`
		Control string `xml:"controlURL"`
	} `xml:"serviceList>service"`
	Devices []upnpDevice `xml:"deviceList>device"`
}

// parseRenderer finds the AVTransport service in the description at loc.
func parseRenderer(loc string, desc []byte) (dlnaRenderer, error) {
	var root struct {
		Base   string     `xml:"URLBase"`
		Device upnpDevice `xml:"device"`
	}
	if err := xml.Unmarshal(desc, &root); err != nil {
		return dlnaRenderer{}, err
	}
	base, err := url.Parse(loc)
	if err != nil {
		return dlnaRenderer{}, err
	}
	if root.Base != "" {
		if b, err := url.Parse(root.Base); err == nil {
			base = b
		}
	}
	stack := []upnpDevice{root.Device}
	for len(stack) > 0 {
		d := stack[0]
		stack = append(stack[1:], d.Devices...)
		for _, s := range d.Services {
			if !strings.HasPrefix(s.Type, "urn:schemas-upnp-org:service:AVTransport:") {
				continue
			}
			ctl, err := base.Parse(strings.TrimSpace(s.Control))
			if err != nil {
				return dlnaRenderer{}, err
			}
			return dlnaRenderer{Name: root.Device.Name, Maker: root.Device.Maker, Host: base.Hostname(), Service: s.Type, Control: ctl.String()}, nil
		}
	}
	return dlnaRenderer{}, errors.New("no AVTransport service")
}

// dlnaRenderers finds the renderers on the LAN.
func dlnaRenderers() ([]dlnaRenderer, error) {
	locs, err := ssdpSearch(3 * time.Second)
	if err != nil {
		return nil, err
	}
	hc := http.Client{Timeout: 3 * time.Second}
	var rs []dlnaRenderer
	for _, loc := range locs {
		resp, err := hc.Get(loc)
		if err != nil {
			continue
		}
		desc, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if r, err := parseRenderer(loc, desc); err == nil {
			rs = append(rs, r)
		}
	}
	return rs, nil
}

// soap calls action on the renderer's AVTransport with args (XML elements;
// InstanceID 0 is added).
func (r dlnaRenderer) soap(action, args string) error {
	body := `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>` +
		`<u:` + action + ` xmlns:u="` + r.Service + `"><InstanceID>0</InstanceID>` + args + `</u:` + action + `></s:Body></s:Envelope>`
	req, err := http.NewRequest("POST", r.Control, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+r.Service+`#`+action+`"`)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("dlna %s: %w", action, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("dlna %s: %s: %s", action, resp.Status, msg)
	}
	return nil
}

// dlnaFeatures says "live MPEG-TS, no seeking" to the TV.
const dlnaFeatures = "DLNA.ORG_OP=00;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000"

// didl is the DIDL-Lite metadata for the stream at u; some TVs refuse a URI
// without it.
func didl(u string) string {
	var esc strings.Builder
	_ = xml.EscapeText(&esc, []byte(u))
	return `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">` +
		`<item id="0" parentID="-1" restricted="1"><dc:title>smon</dc:title><upnp:class>object.item.videoItem</upnp:class>` +
		`<res protocolInfo="http-get:*:video/mpeg:` + dlnaFeatures + `">` + esc.String() + `</res></item></DIDL-Lite>`
}

// tsFeed hands the muxer's output to the one HTTP client playing it; a new
// client takes over from the last.
type tsFeed struct {
	mu sync.Mutex
	ch chan []byte
}

func (f *tsFeed) attach() chan []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ch != nil {
		close(f.ch)
	}
	f.ch = make(chan []byte, 512)
	return f.ch
}

func (f *tsFeed) detach(ch chan []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ch == ch {
		close(f.ch)
		f.ch = nil
	}
}

// send drops b when the client is behind: live video, not a file.
func (f *tsFeed) send(b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ch != nil {
		select {
		case f.ch <- b:
		default:
		}
	}
}

func (f *tsFeed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "video/mpeg")
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", dlnaFeatures)
	if r.Method == http.MethodHead {
		return
	}
	logx.OKf("dlna", "TV connected from %s", r.RemoteAddr)
	ch := f.attach()
	defer f.detach(ch)
	rc := http.NewResponseController(w)
	for {
		select {
		case b, ok := <-ch:
			if !ok {
				return // another client took over
			}
			if _, err := w.Write(b); err != nil {
				return
			}
			_ = rc.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// castDLNA plays the display on the renderer named target (friendly name or IP).
func castDLNA(d *display.Display, target string, kbps int, addr string, snd *audio.Audio) error {
	rs, err := dlnaRenderers()
	if err != nil {
		return err
	}
	var r dlnaRenderer
	for _, x := range rs {
		if strings.EqualFold(x.Name, target) || x.Host == target {
			r = x
			break
		}
	}
	if r.Control == "" {
		return fmt.Errorf("dlna renderer %q not found, see 'smon list'", target)
	}
	local, err := localIP(r.Host)
	if err != nil {
		return err
	}

	// The muxer writes to a loopback socket; tsFeed passes it on.
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer udp.Close()
	_ = udp.SetReadBuffer(4 << 20)
	feed := &tsFeed{}
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := udp.Read(buf)
			if err != nil {
				return
			}
			feed.send(bytes.Clone(buf[:n]))
		}
	}()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	// The path is the secret: anyone on the LAN could otherwise watch.
	key := make([]byte, 12)
	_, _ = rand.Read(key)
	path := "/" + hex.EncodeToString(key) + ".ts"
	mux := http.NewServeMux()
	mux.Handle(path, feed)
	srv := &http.Server{Handler: mux}
	defer srv.Shutdown(context.Background())
	go func() { _ = srv.Serve(ln) }()

	tail := fmt.Sprintf("mpegtsmux name=mux alignment=7 ! udpsink host=127.0.0.1 port=%d sync=false", udp.LocalAddr().(*net.UDPAddr).Port)
	if snd != nil {
		if src, err := snd.Source(); err != nil {
			logx.Warnf("audio", "audio off: %v", err)
		} else {
			tail += " pulsesrc device=" + src + " ! audioconvert ! audioresample ! audio/x-raw,rate=48000,channels=2 ! avenc_aac ! aacparse ! queue ! mux."
		}
	}
	g, err := d.Pipeline(kbps, d.W, d.H, d.FPS, d.FPS, tail) // 1 s GOP: the TV joins mid-stream
	if err != nil {
		return err
	}

	u := fmt.Sprintf("http://%s:%d%s", local, ln.Addr().(*net.TCPAddr).Port, path)
	var esc strings.Builder
	_ = xml.EscapeText(&esc, []byte(u))
	var meta strings.Builder
	_ = xml.EscapeText(&meta, []byte(didl(u)))
	if err := r.soap("SetAVTransportURI", "<CurrentURI>"+esc.String()+"</CurrentURI><CurrentURIMetaData>"+meta.String()+"</CurrentURIMetaData>"); err != nil {
		g.Stop()
		return err
	}
	if err := r.soap("Play", "<Speed>1</Speed>"); err != nil {
		g.Stop()
		return err
	}
	d.AtClose(func() { _ = r.soap("Stop", "") }) // Ctrl-C: leave the TV on its own screen
	logx.Infof("dlna", "playing on %s (%s); TVs buffer a few seconds", r.Name, r.Host)
	return g.Wait()
}
