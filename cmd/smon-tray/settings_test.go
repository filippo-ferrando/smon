package main

import (
	"slices"
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	for _, c := range []struct {
		s           settings
		cmd, target string
		want        string
	}{
		{settings{}, "web", "", "web -qr=false"}, // all automatic
		{
			settings{Monitors: 2, Size: "2560x1600", FPS: 60, Codec: "h265", Pos: "left", Scale: 1.5, Input: true, Keyboard: true, TLS: true},
			"web", "", "web -qr=false -monitors 2 -w 2560 -h 1600 -fps 60 -codec h265 -pos left -scale 1.5 -input -keyboard -tls",
		},
		{settings{Mode: "mirror", Monitors: 3, Pos: "left", Scale: 2}, "web", "", "web -qr=false -mode mirror"}, // extend-only settings dropped
		{settings{Codec: "av1", Input: true, TLS: true, AOSP: true}, "cast", "airplay:TV", "cast -qr=false airplay:TV"},
		{
			settings{Input: true, Keyboard: true, AOSP: true, NoAudio: true},
			"cast", "miracast:Living Room",
			"cast -qr=false -input -keyboard -audio=false -aosp miracast:Living Room",
		},
		{settings{Monitors: 2, TLS: true, Input: true}, "usb", "", "usb -qr=false -input"},
	} {
		got := c.s.args(c.cmd, c.target)
		// the target is one argument even with spaces in it
		if c.cmd == "cast" && got[len(got)-1] != c.target {
			t.Errorf("%+v: target %q not last", c.s, c.target)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%+v %s:\n got  %s\n want %s", c.s, c.cmd, strings.Join(got, " "), c.want)
		}
	}
	if !slices.Contains(settings{}.args("web", ""), "-qr=false") {
		t.Error("no -qr=false")
	}
}
