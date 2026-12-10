package cast

import (
	"fmt"
	"os/exec"
	"strings"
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

// List prints the AirPlay, Google Cast, Miracast and DLNA receivers in reach, as cast targets.
func List() error {
	ap, err := airplayReceivers()
	if err != nil {
		return err
	}
	for name, addr := range ap {
		fmt.Printf("airplay:%s\t(%s)\n", name, addr)
	}
	gc, err := castReceivers()
	if err != nil {
		return err
	}
	for name, addr := range gc {
		fmt.Printf("chromecast:%s\t(%s)\n", name, addr)
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	peers, err := findMiracast(bus, 10*time.Second)
	if err != nil {
		return err
	}
	for _, p := range peers {
		fmt.Printf("miracast:%s\t(%s)\n", p.Name, p.MAC)
	}
	rs, err := dlnaRenderers()
	if err != nil {
		return err
	}
	for _, r := range rs {
		fmt.Printf("dlna:%s\t(%s)\n", r.Name, r.Host)
	}
	return nil
}
