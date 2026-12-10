// Package cast streams a display to TVs and receivers: Miracast over Wi-Fi
// Direct, open AirPlay receivers, TV browsers (LG webOS, Samsung Tizen,
// Android over network adb), DLNA renderers, Google Cast and Roku (HLS),
// and SRT, RTSP or RTMP URLs.
package cast

import (
	"errors"
	"fmt"
	"strings"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/touch"
)

// targets is what Cast takes, for errors and usage.
const targets = "miracast:<name|mac>, airplay:<name|host:port>, webos:<tv-ip>, samsung:<tv-ip>, adb:<ip[:port]>, dlna:<name|ip>, chromecast:<name|ip>, roku:<ip>, or an srt://, rtsp:// or rtmp:// URL"

// Check says why target can't stream codec, or nil: before any monitor or
// share picker appears.
func Check(target, codec string) error {
	proto, _, _ := strings.Cut(target, ":")
	switch proto {
	case "miracast", "airplay", "dlna", "chromecast", "roku":
		if codec != "h264" {
			return fmt.Errorf("-codec %s: %s receivers take H.264 only", codec, proto)
		}
	case "webos", "samsung", "adb":
	default:
		if _, ok := urlSinks[proto]; !ok {
			return errors.New("target must be " + targets + ", see 'smon list'")
		}
		return checkURL(target, codec)
	}
	return nil
}

// Browser reports whether target opens the WebRTC viewer in a TV's browser.
func Browser(target string) bool {
	proto, _, _ := strings.Cut(target, ":")
	return proto == "webos" || proto == "samsung" || proto == "adb"
}

// Buffered reports whether target is a TV player that buffers seconds of
// stream (HLS, DLNA, stream URLs): a higher frame rate buys nothing there.
func Buffered(target string) bool {
	proto, _, _ := strings.Cut(target, ":")
	_, isURL := urlSinks[proto]
	return isURL || proto == "dlna" || proto == "chromecast" || proto == "roku"
}

// AAC reports whether target's audio is AAC (else Opus, or none for AirPlay).
func AAC(target string) bool {
	proto, _, _ := strings.Cut(target, ":")
	switch proto {
	case "miracast", "dlna", "chromecast", "roku":
		return true
	}
	_, isURL := urlSinks[proto]
	return isURL
}

// Options are the Miracast extras.
type Options struct {
	AOSP     bool            // the fix for Android-based sinks (see wfdts.go)
	Touch    *touch.Touch    // the TV's touch and pointer drive this (UIBC); nil: none
	Keyboard *touch.Keyboard // the TV's keys drive this (UIBC); nil: none
}

// Cast streams the display to target (see targets).
func Cast(d *display.Display, target string, kbps int, addr string, snd *audio.Audio, opts Options) error {
	proto, name, _ := strings.Cut(target, ":")
	switch proto {
	case "webos":
		return castWebOS(d, name, kbps, addr, snd)
	case "samsung":
		return castSamsung(d, name, kbps, addr, snd)
	case "adb":
		return castADB(d, name, kbps, addr, snd)
	case "dlna":
		return castDLNA(d, name, kbps, addr, snd)
	case "chromecast":
		return castGoogle(d, name, kbps, addr, snd)
	case "roku":
		return castRoku(d, name, kbps, addr, snd)
	case "miracast":
		return castMiracast(d, name, kbps, snd, opts)
	case "airplay":
		if strings.Contains(name, ":") { // host:port given directly
			return castAirPlay(d, name, kbps)
		}
		receivers, err := airplayReceivers()
		if err != nil {
			return err
		}
		rcv, ok := receivers[name]
		if !ok {
			return fmt.Errorf("airplay receiver %q not found", name)
		}
		return castAirPlay(d, rcv, kbps)
	}
	if _, ok := urlSinks[proto]; ok {
		return castURL(d, target, kbps, snd)
	}
	return errors.New("target must be " + targets + ", see 'smon list'")
}
