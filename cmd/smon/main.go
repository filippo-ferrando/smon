// Command smon creates a virtual second monitor on umbriel, Hyprland, Sway or KDE Plasma and
// streams it over WebRTC (browser), USB (Android, via adb), Miracast,
// AirPlay, TV browsers (webOS, Samsung, adb), DLNA, Google Cast, Roku, or
// an SRT, RTSP or RTMP URL.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"smon/internal/logx"

	"smon/internal/audio"
	"smon/internal/cast"
	"smon/internal/compositor"
	"smon/internal/display"
	"smon/internal/gst"
	"smon/internal/touch"
	"smon/internal/web"
)

func main() {
	closeOnSignal() // before any output exists: Ctrl-C at the share picker too
	o := parseArgs(os.Args[1:])
	logx.SetVerbose(o.verbose || logx.Verbose())
	if o.cmd == "doctor" {
		os.Exit(doctor(o))
	}
	if o.cmd == "list" {
		if err := cast.List(o.json); err != nil {
			logx.Fatal(err)
		}
		return
	}
	if o.cmd == "cast" && (o.input || o.keyboard) && !strings.HasPrefix(o.target, "miracast:") {
		logx.Usagef("-input and -keyboard work only with web, usb and miracast")
	}
	codec, err := gst.CodecByName(o.codec)
	if err != nil {
		logx.Fatal(err)
	}
	if o.cmd == "cast" {
		if err := cast.Check(o.target, codec.Name); err != nil {
			logx.Usagef("%v", err)
		}
	}
	if codec != gst.H264 {
		if err := codec.Check(); err != nil {
			logx.Fatal(err)
		}
		if cast.Browser(o.target) {
			logx.Warnf("cast", "-codec %s: the TV's browser may not decode it; use -codec h264 if the picture stays black", codec.Name)
		}
	}
	fit := autoSettings(&o, codec)
	comp, err := compositor.Detect(o.compositor)
	if err != nil {
		logx.Fatal(err)
	}
	if o.cmd == "usb" {
		if err := web.ADBDevice(); err != nil { // fail before the share picker
			logx.Fatal(err)
		}
	}

	snd := newAudio(o)
	spec := compositor.OutputSpec{W: o.width, H: o.height, FPS: o.fps, Pos: o.pos, Scale: o.scale}
	d, err := display.New(comp, spec, o.mode, 1)
	if err != nil {
		logx.Fatal(err)
	}
	d.Codec = codec
	if snd != nil {
		snd.Bind(d)
	}
	open.add(d)

	var (
		tch *touch.Touch
		pen *touch.Pen
		kbd *touch.Keyboard
	)
	if o.input {
		if tch, pen, err = d.EnableTouch(); err != nil {
			d.Close()
			logx.Fatal(err)
		}
	}
	if o.keyboard {
		if kbd, err = touch.NewKeyboard(); err != nil {
			d.Close()
			logx.Fatal(err)
		}
		d.AtClose(kbd.Close)
		logx.OKf("keyboard", "keyboard input enabled: viewers can type into the desktop")
	}
	opts := web.Options{
		Touch: tch, Pen: pen, Keyboard: kbd, Audio: snd, Rotate: o.rotate && o.mode == "extend", TLS: o.tls, QR: o.qr, NewToken: o.newToken,
		FitViewer: fit, AutoScale: !o.set["scale"] && comp.Name() != "x11", // X11 has no per-monitor scale
	}
	if o.monitors > 1 {
		opts.Monitors = o.monitors
		opts.NewMonitor = func(n int, portrait bool) (*display.Display, *touch.Touch, *touch.Pen, error) {
			return newMonitor(comp, spec, codec, o, n, portrait)
		}
		opts.CloseMonitor = open.close
	}
	switch o.cmd {
	case "web":
		err = web.Serve(d, o.addr, o.kbps, opts)
	case "usb":
		err = web.ServeUSB(d, o.addr, o.kbps, opts)
	default:
		logx.Event("cast", map[string]any{"target": o.target, "state": "starting"})
		err = cast.Cast(d, o.target, o.kbps, o.addr, snd, cast.Options{AOSP: o.aosp, Touch: tch, Keyboard: kbd})
		logx.Event("cast", map[string]any{"target": o.target, "state": "stopped"})
	}
	shutdown() // waits for a Ctrl-C's teardown, if one is running
	if signaled.Load() {
		select {} // the Ctrl-C stopped the stream: not an error; the handler exits
	}
	if err != nil {
		logx.Fatal(err)
	}
}

// autoSettings fills in the frame rate and bitrate the command line left out,
// for the lowest latency at the best quality this machine and receiver
// allow, and reports whether web monitors take their viewer's size.
//   - size: a web or usb monitor in extend mode follows its viewer's screen;
//     Miracast takes the TV's best mode (see cast); else -w x -h.
//   - frame rate: 60 when the encoder needs at most half a 60 fps frame
//     (8 ms) at the largest size it will encode, so it adds no queueing;
//     30 for buffered TV players, where it buys nothing.
//   - bitrate: 0, which the pipelines turn into gst.AutoKbps for the size
//     they encode (and web's adaptive bitrate takes as its ceiling).
func autoSettings(o *options, codec *gst.Codec) (fit bool) {
	fit = (o.cmd == "web" || o.cmd == "usb") && o.mode == "extend" && o.rotate &&
		!o.set["w"] && !o.set["h"] && !o.portrait
	if !o.set["kbps"] {
		o.kbps = 0
	}
	if o.set["fps"] {
		return fit
	}
	o.fps = 30
	if o.cmd == "cast" && cast.Buffered(o.target) {
		return fit
	}
	w, h := o.width, o.height
	if fit {
		w, h = 2560, 1600 // the largest a viewer can ask for (web.fitMaxLong)
	}
	if enc, t := gst.FrameTime(codec, w, h, 60, gst.AutoKbps(codec, w, h, 60)); t > 0 && t <= 8*time.Millisecond {
		o.fps = 60
		logx.Infof("auto", "60 fps: %s encodes %dx%d in %.1f ms (-fps to choose)", enc, w, h, float64(t.Microseconds())/1000)
	} else if t > 0 {
		logx.Infof("auto", "30 fps: %s needs %.1f ms per %dx%d frame, too slow for 60 (-fps to choose)", enc, float64(t.Microseconds())/1000, w, h)
	}
	return fit
}

// newMonitor makes smon's monitor n for a viewer: like monitor 1, upright
// when the viewer's screen is.
func newMonitor(comp compositor.Compositor, spec compositor.OutputSpec, codec *gst.Codec, o options, n int, portrait bool) (*display.Display, *touch.Touch, *touch.Pen, error) {
	if portrait != (spec.H > spec.W) {
		spec.W, spec.H = spec.H, spec.W
	}
	spec.Name = ""   // SMON-n
	spec.Pos = o.pos // beside the others, like monitor 1
	d, err := display.New(comp, spec, o.mode, n)
	if err != nil {
		return nil, nil, nil, err
	}
	d.Codec = codec
	open.add(d)
	var (
		tch *touch.Touch
		pen *touch.Pen
	)
	if o.input {
		if tch, pen, err = d.EnableTouch(); err != nil {
			logx.Warnf(monitorScope(n), "no touch input: %v", err)
		}
	}
	return d, tch, pen, nil
}

// displays are the monitors open now, so a signal closes them all.
type displays struct {
	mu  sync.Mutex
	set map[*display.Display]bool
}

var open = &displays{set: map[*display.Display]bool{}}

func (o *displays) add(d *display.Display) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.set[d] = true
}

// close closes d once, whoever gets there first (Serve or a signal).
func (o *displays) close(d *display.Display) {
	o.mu.Lock()
	open := o.set[d]
	delete(o.set, d)
	o.mu.Unlock()
	if open {
		d.Close()
	}
}

func (o *displays) closeAll() {
	o.mu.Lock()
	all := make([]*display.Display, 0, len(o.set))
	for d := range o.set {
		all = append(all, d)
	}
	o.mu.Unlock()
	for _, d := range all {
		o.close(d)
	}
}

// newAudio returns the audio output for this run, or nil for video only.
// AirPlay mirroring carries no audio; Miracast and URL targets send AAC,
// everything else Opus.
func newAudio(o options) *audio.Audio {
	if !o.audio || strings.HasPrefix(o.target, "airplay:") {
		return nil
	}
	return audio.New(!cast.AAC(o.target))
}

// signals are Ctrl-C, SIGTERM and SIGHUP; the second one stops waiting for
// the monitors to close.
var (
	signals  = make(chan os.Signal, 2)
	signaled atomic.Bool
)

// closeOnSignal removes the virtual outputs on Ctrl-C, SIGTERM or SIGHUP
// (closing the terminal, unless run under nohup), then exits.
func closeOnSignal() {
	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		sigs = append(sigs, syscall.SIGHUP)
	}
	signal.Notify(signals, sigs...)
	go func() {
		<-signals
		signaled.Store(true)
		shutdown()
		os.Exit(0)
	}()
}

var shutdownOnce sync.Once

// shutdown closes every monitor, once: whoever comes second (main, when the
// stream ends because of the Ctrl-C, or the signal) waits for it, so the
// process cannot exit halfway. If closing hangs (the capture does not stop)
// it gives up after closeTimeout or a second Ctrl-C, and removes the virtual
// outputs anyway.
func shutdown() {
	shutdownOnce.Do(func() {
		done := make(chan struct{})
		go func() {
			open.closeAll()
			close(done)
		}()
		select {
		case <-done:
		case <-signals:
			logx.Warnf("", "removing the virtual monitors without waiting")
		case <-time.After(closeTimeout):
			logx.Warnf("", "closing is stuck; removing the virtual monitors anyway")
		}
		display.DestroyOutputs() // also any whose share picker is still up
	})
}

const closeTimeout = 5 * time.Second

// monitorScope names monitor n in log lines.
func monitorScope(n int) string { return fmt.Sprint("monitor ", n) }
