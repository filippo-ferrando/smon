package compositor

import (
	"slices"
	"testing"
)

func TestParseMonitors(t *testing.T) {
	outs := parseMonitors("Monitors: 3\n 0: +eDP-1 1920/344x1080/194+0+0  eDP-1\n 1: +*HDMI-1 2560/597x1440/336+1920+0  HDMI-1\n 2: SMON-1 1920/508x1080/285+4480+0\n")
	if len(outs) != 3 || outs[0].Name != "HDMI-1" || outs[0].Position.X != 1920 || outs[0].Logical.Width != 2560 ||
		outs[2].Name != "SMON-1" || outs[2].Position.X != 4480 || outs[2].Logical.Height != 1080 {
		t.Fatalf("%+v", outs)
	}
}

func TestParseScreen(t *testing.T) {
	q := "Screen 0: minimum 320 x 200, current 3840 x 1080, maximum 16384 x 16384\n" +
		"eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 344mm x 194mm\n" +
		"VIRTUAL1 disconnected 1920x1080+1920+0 (normal left inverted right x axis y axis) 0mm x 0mm\n" +
		"VIRTUAL2 disconnected (normal left inverted right x axis y axis)\n"
	w, h, free := parseScreen(q)
	if w != 3840 || h != 1080 || !slices.Equal(free, []string{"VIRTUAL2"}) {
		t.Fatalf("%d x %d, free %q", w, h, free)
	}
}

func TestCTM(t *testing.T) {
	var o Output
	o.Position.X, o.Logical.Width, o.Logical.Height = 1920, 1920, 1080
	if got := ctm(o, 3840, 1080); !slices.Equal(got, []string{"0.500000", "0", "0.500000", "0", "1.000000", "0.000000", "0", "0", "1"}) {
		t.Fatalf("%q", got)
	}
}
