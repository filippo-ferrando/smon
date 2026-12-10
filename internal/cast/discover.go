package cast

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/godbus/dbus/v5"
)

// avahiService is one service avahi-browse resolved.
type avahiService struct {
	Name string // instance name
	Addr string // host:port
	TXT  string // the TXT records, quoted, space separated
}

// avahiBrowse resolves the IPv4 instances of service (e.g. _airplay._tcp).
func avahiBrowse(service string) ([]avahiService, error) {
	out, err := exec.Command("avahi-browse", "-rptk", service).Output()
	if err != nil {
		return nil, fmt.Errorf("avahi-browse: %w", err)
	}
	var found []avahiService
	for l := range strings.SplitSeq(string(out), "\n") {
		// =;iface;IPv4;name;type;domain;host;address;port;txt
		f := strings.Split(l, ";")
		if len(f) < 9 || f[0] != "=" || f[2] != "IPv4" {
			continue
		}
		s := avahiService{Name: unescapeAvahi(f[3]), Addr: f[7] + ":" + f[8]}
		if len(f) > 9 {
			s.TXT = unescapeAvahi(strings.Join(f[9:], ";"))
		}
		found = append(found, s)
	}
	return found, nil
}

// txtValue is key's value in avahi's TXT field ("fn=Living Room" "md=…").
func txtValue(txt, key string) string {
	_, v, ok := strings.Cut(txt, `"`+key+"=")
	if !ok {
		return ""
	}
	v, _, _ = strings.Cut(v, `"`)
	return v
}

// airplayReceivers browses _airplay._tcp via avahi; name -> host:port.
func airplayReceivers() (map[string]string, error) {
	ss, err := avahiBrowse("_airplay._tcp")
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for _, s := range ss {
		found[s.Name] = s.Addr
	}
	return found, nil
}

// castReceivers browses _googlecast._tcp; friendly name -> host:port.
func castReceivers() (map[string]string, error) {
	ss, err := avahiBrowse("_googlecast._tcp")
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for _, s := range ss {
		name := txtValue(s.TXT, "fn")
		if name == "" {
			name = s.Name
		}
		found[name] = s.Addr
	}
	return found, nil
}

// unescapeAvahi turns avahi-browse -p escapes like \032 back into bytes.
func unescapeAvahi(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var c byte
			if _, err := fmt.Sscanf(s[i+1:i+4], "%03d", &c); err == nil {
				b.WriteByte(c)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Receiver is one place smon can show the monitor, as `smon list` reports it.
type Receiver struct {
	Kind    string `json:"kind"`             // web, usb, miracast, airplay, webos, samsung, chromecast, dlna
	Name    string `json:"name"`             // what the device calls itself
	Detail  string `json:"detail,omitempty"` // maker, model, signal, address
	Target  string `json:"target,omitempty"` // for smon cast; empty for web and usb
	Command string `json:"command"`          // the command line that uses it, shell-quoted
	Latency string `json:"latency"`          // lowest, low or seconds
}

// latencyRank orders kinds from the lowest latency: WebRTC and the
// Wi-Fi Direct link first, buffered TV players (HLS, DLNA) last.
var latencyRank = map[string]int{"web": 0, "usb": 0, "miracast": 1, "airplay": 1, "webos": 1, "samsung": 1, "chromecast": 2, "dlna": 2}

// Discover finds every receiver in reach, all kinds at once (about 10 s,
// the Miracast scan). notes are the kinds that could not be searched.
func Discover() (rs []Receiver, notes []string) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	run := func(kind string, f func() ([]Receiver, error)) {
		wg.Go(func() {
			found, err := f()
			mu.Lock()
			defer mu.Unlock()
			rs = append(rs, found...)
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s: %v (see `smon doctor`)", kind, err))
			}
		})
	}
	run("usb", adbReceivers)
	run("miracast", miracastReceivers)
	run("airplay", airplayList)
	run("chromecast", chromecastList)
	run("dlna", dlnaList)
	wg.Wait()

	rs = append(rs, Receiver{Kind: "web", Name: "any browser on this network", Detail: "tablet, phone or laptop: open the URL or scan the QR code smon prints", Command: "smon web", Latency: "lowest"})
	uniqueTargets(rs)
	slices.SortStableFunc(rs, func(a, b Receiver) int {
		if d := latencyRank[a.Kind] - latencyRank[b.Kind]; d != 0 {
			return d
		}
		return strings.Compare(a.Kind+a.Name, b.Kind+b.Name)
	})
	slices.Sort(notes)
	return rs, notes
}

// List prints what Discover finds, lowest latency first, with the command
// for each; as JSON if asJSON.
func List(asJSON bool) error {
	if !asJSON {
		fmt.Println("searching for receivers (about 10 s)...")
	}
	rs, notes := Discover()
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Receivers []Receiver `json:"receivers"`
			Notes     []string   `json:"notes,omitempty"`
		}{rs, notes})
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	group := ""
	for _, r := range rs {
		if r.Latency != group {
			group = r.Latency
			fmt.Fprintf(tw, "\n%s\n", map[string]string{
				"lowest":  "Lowest latency: a real second monitor",
				"low":     "Low latency: the TV or receiver joins as a monitor",
				"seconds": "Seconds of delay (the TV buffers): for video and slides, not desktop work",
			}[group])
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.Command, r.Name, r.Detail)
	}
	_ = tw.Flush()
	if len(rs) == 1 { // only smon web
		fmt.Println("\nno TVs or receivers found: for Miracast, open the TV's Screen Mirroring / Screen Share app and run smon list again")
	}
	for _, n := range notes {
		fmt.Println("\nnot searched: " + n)
	}
	return nil
}

// uniqueTargets switches receivers whose name another of the same kind
// shares to their address, so each command reaches one device.
func uniqueTargets(rs []Receiver) {
	seen := map[string]int{}
	for _, r := range rs {
		seen[r.Kind+":"+r.Name]++
	}
	for i, r := range rs {
		if r.Target == "" || seen[r.Kind+":"+r.Name] < 2 {
			continue
		}
		if addr := addrOf(r.Detail); addr != "" {
			if host, _, err := net.SplitHostPort(addr); err == nil && r.Kind != "airplay" { // only airplay: takes host:port
				addr = host
			}
			rs[i].Target = r.Kind + ":" + addr
			rs[i].Command = "smon cast " + shellQuote(rs[i].Target)
		}
	}
}

// addrOf is the address at the end of a Detail ("…, 192.168.1.5").
func addrOf(detail string) string {
	f := strings.Split(detail, ", ")
	return f[len(f)-1]
}

// castReceiver is a Receiver for smon cast kind:target.
func castReceiver(kind, name, target, latency string, detail ...string) Receiver {
	t := kind + ":" + target
	var d []string
	for _, s := range detail {
		if s = strings.TrimSpace(s); s != "" {
			d = append(d, s)
		}
	}
	return Receiver{Kind: kind, Name: name, Detail: strings.Join(d, ", "), Target: t, Command: "smon cast " + shellQuote(t), Latency: latency}
}

// shellQuote quotes s for a POSIX shell (and fish), when it needs it.
func shellQuote(s string) string {
	safe := s != ""
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_@%+=:,./-", c)) {
			safe = false
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func adbReceivers() ([]Receiver, error) {
	if _, err := exec.LookPath("adb"); err != nil {
		return nil, nil // no adb: nothing to report, smon usb is optional
	}
	out, err := exec.Command("adb", "devices", "-l").Output()
	if err != nil {
		return nil, err
	}
	var rs []Receiver
	for _, d := range parseADBDevices(string(out)) {
		rs = append(rs, Receiver{Kind: "usb", Name: d, Detail: "Android over USB, no Wi-Fi needed", Command: "smon usb", Latency: "lowest"})
	}
	return rs, nil
}

// parseADBDevices reads `adb devices -l`: the model of each ready device.
func parseADBDevices(out string) []string {
	var ds []string
	for l := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || f[1] != "device" {
			continue
		}
		name := f[0]
		for _, kv := range f[2:] {
			if m, ok := strings.CutPrefix(kv, "model:"); ok {
				name = strings.ReplaceAll(m, "_", " ")
			}
		}
		ds = append(ds, name)
	}
	return ds
}

func miracastReceivers() ([]Receiver, error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	peers, err := findMiracast(bus, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var rs []Receiver
	for _, p := range peers {
		signal := ""
		if p.Strength > 0 {
			signal = fmt.Sprintf("signal %d%%", p.Strength)
		}
		rs = append(rs, castReceiver("miracast", p.Name, p.Name, "low", p.Maker, p.Model, signal, p.MAC))
	}
	return rs, nil
}

func airplayList() ([]Receiver, error) {
	ss, err := avahiBrowse("_airplay._tcp")
	var rs []Receiver
	for _, s := range ss {
		note := ""
		if !airplayMirrors(txtValue(s.TXT, "features")) {
			note = "no screen mirroring advertised"
		}
		rs = append(rs, castReceiver("airplay", s.Name, s.Name, "low", txtValue(s.TXT, "model"), note, s.Addr))
	}
	return rs, err
}

// airplayMirrors reads the AirPlay features TXT value ("0x5A7FFFF7,0x1E"):
// bit 7 is screen mirroring. Missing features count as yes.
func airplayMirrors(features string) bool {
	lo, _, _ := strings.Cut(features, ",")
	n, err := strconv.ParseUint(strings.TrimPrefix(lo, "0x"), 16, 32)
	return err != nil || n&(1<<7) != 0
}

func chromecastList() ([]Receiver, error) {
	ss, err := avahiBrowse("_googlecast._tcp")
	var rs []Receiver
	for _, s := range ss {
		name := txtValue(s.TXT, "fn")
		if name == "" {
			name = s.Name
		}
		rs = append(rs, castReceiver("chromecast", name, name, "seconds", txtValue(s.TXT, "md"), s.Addr))
	}
	return rs, err
}

// dlnaList lists DLNA renderers; for LG and Samsung TVs it also offers their
// browser targets, which stream WebRTC instead of a buffered video.
func dlnaList() ([]Receiver, error) {
	found, err := dlnaRenderers()
	var rs []Receiver
	for _, r := range found {
		rs = append(rs, castReceiver("dlna", r.Name, r.Name, "seconds", r.Maker, r.Host))
		switch maker := strings.ToLower(r.Maker); {
		case strings.Contains(maker, "lg"):
			rs = append(rs, castReceiver("webos", r.Name, r.Host, "low", "the TV's browser over WebRTC", r.Host))
		case strings.Contains(maker, "samsung"):
			rs = append(rs, castReceiver("samsung", r.Name, r.Host, "low", "the TV's browser over WebRTC", r.Host))
		}
	}
	return rs, err
}
