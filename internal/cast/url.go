package cast

// Generic outputs: SRT, RTSP (push to a server) and RTMP. The target is a
// URL handed to GStreamer, so anything that plays these (OBS, VLC, ffplay,
// MediaMTX, a streaming service) can receive smon.

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/gst"
	"smon/internal/logx"
)

// urlSink is how one URL scheme leaves the pipeline.
type urlSink struct {
	element string   // the sink, checked before the share picker
	pkg     string   // where it comes from, for the error
	codecs  []string // video codecs its container carries
	tail    string   // %s is the URL; the muxer is named mux
}

var urlSinks = map[string]urlSink{
	"srt": {
		"srtsink", "gst-plugins-bad",
		[]string{"h264", "h265"},
		`mpegtsmux name=mux alignment=7 ! srtsink uri="%s" wait-for-connection=false sync=false`,
	},
	"rtsp": {
		"rtspclientsink", "gst-rtsp-server",
		[]string{"h264", "h265", "av1"},
		`rtspclientsink name=mux location="%s"`,
	},
	"rtmp": {
		"rtmp2sink", "gst-plugins-bad",
		[]string{"h264"},
		`flvmux name=mux streamable=true ! rtmp2sink location="%s" sync=false`,
	},
}

func init() {
	urlSinks["rtsps"] = urlSinks["rtsp"]
	urlSinks["rtmps"] = urlSinks["rtmp"]
}

// checkURL says why target (scheme://...) can't carry codec, or nil.
func checkURL(target, codec string) error {
	scheme, _, _ := strings.Cut(target, ":")
	s := urlSinks[scheme]
	if !slices.Contains(s.codecs, codec) {
		return fmt.Errorf("-codec %s: %s carries %s only", codec, scheme, strings.Join(s.codecs, ", "))
	}
	if !gst.HasElement(s.element) {
		return fmt.Errorf("%s needs the GStreamer element %s (%s)", scheme, s.element, s.pkg)
	}
	if _, err := url.Parse(target); err != nil {
		return err
	}
	return nil
}

// srtURL makes srt://:port a listener (players connect to smon), unless the
// URL already says which mode.
func srtURL(target string) string {
	u, err := url.Parse(target)
	if err != nil || u.Hostname() != "" || u.Query().Has("mode") {
		return target
	}
	q := u.Query()
	q.Set("mode", "listener")
	u.RawQuery = q.Encode()
	return u.String()
}

// castURL streams the display to target until the pipeline stops.
func castURL(d *display.Display, target string, kbps int, snd *audio.Audio) error {
	scheme, _, _ := strings.Cut(target, ":")
	if scheme == "srt" {
		target = srtURL(target)
	}
	tail := fmt.Sprintf(urlSinks[scheme].tail, target)
	if snd != nil {
		if src, err := snd.Source(); err != nil {
			logx.Warnf("audio", "audio off: %v", err)
		} else {
			tail += " pulsesrc device=" + src + " ! audioconvert ! audioresample ! audio/x-raw,rate=48000,channels=2 ! avenc_aac ! aacparse ! queue ! mux."
		}
	}
	g, err := d.Pipeline(kbps, d.W, d.H, d.FPS, d.FPS, tail) // 1 s GOP: no keyframe request path
	if err != nil {
		return err
	}
	logx.OKf(scheme, "streaming to %s", target)
	return g.Wait()
}
