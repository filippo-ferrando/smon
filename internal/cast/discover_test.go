package cast

import (
	"slices"
	"testing"
)

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"miracast:AA:BB:CC:DD:EE:FF": "miracast:AA:BB:CC:DD:EE:FF",
		"miracast:Living Room TV":    "'miracast:Living Room TV'",
		"airplay:Bob's TV":           `'airplay:Bob'\''s TV'`,
		"miracast:[LG] webOS TV":     "'miracast:[LG] webOS TV'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestParseADBDevices(t *testing.T) {
	out := "List of devices attached\nR52T1234 device usb:1-2 product:gts8 model:SM_X700 device:gts8 transport_id:1\nZX1 unauthorized usb:1-3 transport_id:2\n\n"
	if got := parseADBDevices(out); !slices.Equal(got, []string{"SM X700"}) {
		t.Errorf("got %q", got)
	}
}

func TestAirplayMirrors(t *testing.T) {
	if !airplayMirrors("0x5A7FFFF7,0x1E") || airplayMirrors("0x00000001") || !airplayMirrors("") {
		t.Error("features bit 7")
	}
}

// Two receivers of one kind with one name get their address as target.
func TestUniqueTargets(t *testing.T) {
	rs := []Receiver{
		castReceiver("chromecast", "TV", "TV", "seconds", "Chromecast", "10.0.0.5:8009"),
		castReceiver("chromecast", "TV", "TV", "seconds", "Chromecast", "10.0.0.6:8009"),
		castReceiver("miracast", "TV", "TV", "low", "LG", "aa:bb:cc:dd:ee:ff"),
	}
	uniqueTargets(rs)
	if rs[0].Command != "smon cast chromecast:10.0.0.5" || rs[1].Target != "chromecast:10.0.0.6" || rs[2].Command != "smon cast miracast:TV" {
		t.Errorf("%+v", rs)
	}
}
