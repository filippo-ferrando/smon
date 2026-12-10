// Package display captures a screen through the xdg-desktop-portal
// ScreenCast interface (or directly, on X11): a new virtual output (extend)
// or an existing one (mirror), and encodes it.
package display

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"smon/internal/logx"

	"smon/internal/compositor"
	"smon/internal/config"
	"smon/internal/gst"
	"smon/internal/touch"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// Display is a portal screencast of either a new virtual output (extend) or
// an existing one (mirror).
type Display struct {
	N          int // smon's monitor number, 1 for the first
	W, H, FPS  int
	Codec      *gst.Codec // what Pipeline encodes; nil is H.264
	virtual    bool
	comp       compositor.Compositor
	direct     compositor.DirectCapture // captured without the portal (X11); nil: portal
	want       string                   // extend: the virtual output's name ("" until the portal names it)
	portalOut  bool                     // extend: the portal creates the output (compositor.PortalOutput)
	spec       compositor.OutputSpec    // extend: what was asked for, for a portal-made output
	before     []compositor.Output      // extend, portal-made: the outputs before it existed
	output     string                   // captured output name (the virtual one, or the mirrored screen)
	touch      *touch.Touch             // virtual touchscreen, if input is enabled
	pen        *touch.Pen               // virtual pen tablet, if input is enabled
	cleanup    []func()                 // extra teardown, run by Close
	outMu      sync.Mutex               // output and want, once settle may set them
	settleOnce sync.Once
	done       chan struct{} // stops the layout watcher
	node       uint32
	fd         *os.File
	conn       *dbus.Conn
}

// New starts a screencast. mode "extend" creates a virtual output next to the
// existing ones (SMON-1 where smon names it); "mirror" duplicates an existing screen. The first run of
// each mode shows the share picker; its restore token (one per mode) makes
// later runs silent.
//
// n numbers smon's monitors from 1: each has its own output name (SMON-n
// where smon names it), restore token and input devices.
func New(comp compositor.Compositor, spec compositor.OutputSpec, mode string, n int) (*Display, error) {
	n = max(n, 1)
	if spec.Name == "" {
		spec.Name = compositor.MonitorName(n)
	}
	d := &Display{N: n, W: spec.W, H: spec.H, FPS: spec.FPS, comp: comp, virtual: mode == "extend", spec: spec}
	hint := "in the share picker choose the screen to duplicate"
	switch mode {
	case "extend":
		if _, ok := comp.(compositor.PortalOutput); ok {
			d.portalOut = true
			d.before, _ = comp.Outputs() // best effort: names the output when the portal does not
			hint = "in the share dialog allow the new virtual display (on Plasma 6.8+ choose its resolution there)"
			if comp.Name() == "gnome" {
				hint = "in the share dialog choose the virtual monitor"
			}
			break
		}
		name, err := comp.CreateOutput(spec)
		if err != nil {
			return nil, err
		}
		d.want = name
		track(comp, name)
		d.done = make(chan struct{})
		go comp.WatchLayout(name, d.done)
		hint = "in the share picker choose " + name
	case "mirror":
	default:
		return nil, fmt.Errorf("bad -mode %q (extend|mirror)", mode)
	}
	if dc, ok := comp.(compositor.DirectCapture); ok {
		if err := d.startDirect(mode, dc); err != nil {
			d.Close()
			return nil, err
		}
		return d, nil
	}
	if _, err := os.Stat(d.tokenPath(mode)); err != nil {
		switch comp.Name() {
		case "hyprland":
			hint += " and tick \"Allow a restore token\" so later runs skip the picker"
		case "sway":
			hint += " (xdg-desktop-portal-wlr remembers the choice only with XDPW_PERSIST_MODE set, and never for extend, whose output name changes every run)"
		case "labwc":
			hint += " (xdg-desktop-portal-wlr remembers the choice only with XDPW_PERSIST_MODE set)"
		}
		logx.Hintf("display", "%s", hint)
	}
	if err := d.screencast(mode); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// startDirect sets up capture without the portal: the virtual output in
// extend mode, else the primary screen, at its size.
func (d *Display) startDirect(mode string, dc compositor.DirectCapture) error {
	d.direct = dc
	if mode == "extend" {
		d.output = d.want
		logx.OKf("display", "streaming %s (%dx%d)", d.output, d.W, d.H)
		return nil
	}
	name, err := dc.Primary()
	if err != nil {
		return err
	}
	outs, err := d.comp.Outputs()
	if err != nil {
		return err
	}
	for _, o := range outs {
		if o.Name == name {
			d.W, d.H = o.Logical.Width&^1, o.Logical.Height&^1 // encoders want even sizes
		}
	}
	d.output = name
	logx.OKf("display", "mirroring %s (%dx%d), the primary screen", name, d.W, d.H)
	return nil
}

// Close stops everything the display started, in reverse order, and removes
// the virtual output in extend mode.
func (d *Display) Close() {
	for i := len(d.cleanup) - 1; i >= 0; i-- { // last registered first, like defers
		d.cleanup[i]()
	}
	d.cleanup = nil
	if d.pen != nil {
		d.pen.Close()
		d.pen = nil
		d.comp.UnmapInput(touch.PenDevice.For(d.N))
	}
	if d.touch != nil {
		d.touch.Close()
		d.touch = nil
		d.comp.UnmapInput(touch.TouchDevice.For(d.N))
	}
	if d.fd != nil {
		_ = d.fd.Close()
	}
	if d.conn != nil {
		_ = d.conn.Close()
	}
	if d.virtual {
		if d.done != nil {
			close(d.done)
			d.done = nil
		}
		if d.want != "" && (d.portalOut || untrack(d.want)) {
			d.comp.DestroyOutput(d.want)
		}
	}
}

// outputs are the virtual outputs CreateOutput made that are still there, so
// DestroyOutputs can remove them even while their Display is not done
// starting (the share picker is up) or not done closing.
var outputs = struct {
	sync.Mutex
	m map[string]compositor.Compositor
}{m: map[string]compositor.Compositor{}}

func track(comp compositor.Compositor, name string) {
	outputs.Lock()
	defer outputs.Unlock()
	outputs.m[name] = comp
}

// untrack reports whether name was still tracked, so whoever gets there
// first removes the output, once.
func untrack(name string) bool {
	outputs.Lock()
	defer outputs.Unlock()
	_, ok := outputs.m[name]
	delete(outputs.m, name)
	return ok
}

// DestroyOutputs removes every virtual output smon made that is still there,
// without stopping what captures it: the last resort before exiting when
// Close is stuck, or a Display is not made yet.
func DestroyOutputs() {
	outputs.Lock()
	m := outputs.m
	outputs.m = map[string]compositor.Compositor{}
	outputs.Unlock()
	for name, comp := range m {
		comp.DestroyOutput(name)
	}
}

// Output is the name of the captured output ("" when the portal did not
// say, or not yet).
func (d *Display) Output() string {
	d.outMu.Lock()
	defer d.outMu.Unlock()
	return d.output
}

// inputLater creates the touchscreen and pen for a monitor that does not
// exist yet (GNOME): settle maps them once it does.
func (d *Display) inputLater() (*touch.Touch, *touch.Pen, error) {
	t, err := touch.New(touch.TouchDevice.For(d.N), d.W, d.H)
	if err != nil {
		return nil, nil, err
	}
	d.touch = t
	if p, err := touch.NewPen(touch.PenDevice.For(d.N), d.W, d.H); err == nil {
		d.pen = p
	} else {
		logx.Warnf("pen", "pen input off: %v", err)
	}
	logx.Infof("touch", "touch input enabled once the virtual monitor appears")
	return d.touch, d.pen, nil
}

// settleTimeout is how long settle waits for a caps-sized monitor to appear.
const settleTimeout = 10 * time.Second

// settle finishes setting up a caps-sized monitor (GNOME) once the stream
// runs: finds its name if the portal did not give it, places and scales it,
// and maps the input devices to it.
func (d *Display) settle() {
	deadline := time.Now().Add(settleTimeout)
	name := d.Output()
	for {
		if outs, err := d.comp.Outputs(); err == nil {
			if name == "" {
				name = newSince(d.before, outs)
			}
			if name != "" && slices.ContainsFunc(outs, func(o compositor.Output) bool { return o.Name == name }) {
				break
			}
		}
		if time.Now().After(deadline) {
			logx.Warnf("display", "the virtual monitor did not show up in the display layout: -pos, -scale and -input will not work")
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	d.outMu.Lock()
	d.want, d.output = name, name
	d.outMu.Unlock()
	logx.OKf("display", "streaming %s (%dx%d)", name, d.W, d.H)
	if p, ok := d.comp.(compositor.PortalOutput); ok {
		spec := d.spec
		spec.W, spec.H = d.W, d.H
		if err := p.PlaceOutput(name, spec); err != nil {
			logx.Warnf("display", "placing %s: %v", name, err)
		}
	}
	if d.touch != nil {
		if err := d.comp.MapInput(touch.TouchDevice.For(d.N), name); err != nil {
			logx.Warnf("touch", "touch input: %v", err)
		}
	}
	if d.pen != nil {
		if err := d.comp.MapInput(touch.PenDevice.For(d.N), name); err != nil {
			logx.Warnf("pen", "pen input: %v", err)
		}
	}
}

// newSince returns the first enabled output in outs that is not in before.
func newSince(before, outs []compositor.Output) string {
	seen := make(map[string]bool, len(before))
	for _, o := range before {
		seen[o.Name] = true
	}
	for _, o := range outs {
		if !seen[o.Name] && o.Enabled {
			return o.Name
		}
	}
	return ""
}

// AtClose registers f to run when the display closes (also on Ctrl-C), in
// reverse order of registration.
func (d *Display) AtClose(f func()) { d.cleanup = append(d.cleanup, f) }

// EnableTouch creates a virtual touchscreen and pen tablet mapped to the
// captured output and returns them; viewer touches and pen strokes injected
// into them land on that output. The pen is optional: if it cannot be
// mapped, touch still works and pen is nil.
func (d *Display) EnableTouch() (*touch.Touch, *touch.Pen, error) {
	if d.output == "" && d.capsSized() {
		return d.inputLater()
	}
	if d.output == "" {
		return nil, nil, errors.New("touch input: the portal did not say which output is shared")
	}
	// The device first: KWin can only map one that exists. Nothing is
	// injected before it is mapped.
	t, err := touch.New(touch.TouchDevice.For(d.N), d.W, d.H)
	if err != nil {
		return nil, nil, err
	}
	if err := d.comp.MapInput(touch.TouchDevice.For(d.N), d.output); err != nil {
		t.Close()
		d.comp.UnmapInput(touch.TouchDevice.For(d.N))
		return nil, nil, err
	}
	d.touch = t
	logx.OKf("touch", "touch input enabled on %s", d.output)

	p, err := touch.NewPen(touch.PenDevice.For(d.N), d.W, d.H)
	if err == nil {
		if err = d.comp.MapInput(touch.PenDevice.For(d.N), d.output); err != nil {
			p.Close()
			d.comp.UnmapInput(touch.PenDevice.For(d.N))
		}
	}
	if err != nil {
		logx.Warnf("pen", "pen input off: %v", err)
		return t, nil, nil
	}
	d.pen = p
	return t, p, nil
}

// tokenPath is where the portal restore token for mode is kept: one per mode
// and monitor (monitor 1's file has no number, as before smon had several).
func (d *Display) tokenPath(mode string) string {
	name := "restore_token-" + mode
	if d.N > 1 {
		name += fmt.Sprintf("-%d", d.N)
	}
	return filepath.Join(config.Dir(), name)
}

// checkSource makes sure extend mode really captures the virtual output (and
// not the laptop panel, which would just duplicate it), learns its name when
// the portal made it, and sizes mirror mode to the screen that was picked.
func (d *Display) checkSource(mode string, props map[string]dbus.Variant) error {
	name, _ := props["mapping_id"].Value().(string) // the output name, where the portal sends it
	// xdg-desktop-portal-hyprland ignores the requested source types: its
	// picker also offers windows, regions and workspaces, which come back
	// without mapping_id and would pass for the virtual output below.
	if st, ok := props["source_type"].Value().(uint32); ok && st != 1 && (st != 4 || !d.portalOut) { // 1: monitor, 4: virtual
		want := "the virtual display"
		if mode == "mirror" {
			want = "a screen"
		} else if d.want != "" {
			want = d.want
		}
		return fmt.Errorf("the share picker returned a window, region or workspace, not a whole screen: run again and choose %s", want)
	}
	if name == "" {
		name = d.findOutput(props)
	}
	if mode == "mirror" || d.portalOut {
		if size, ok := propPair(props, "size"); ok && size[0] > 0 && size[1] > 0 && !d.capsSized() {
			if d.portalOut && (size[0] != d.W || size[1] != d.H) {
				logx.Warnf("display", "the virtual display is %dx%d, not the -w/-h %dx%d", size[0], size[1], d.W, d.H)
			}
			d.W, d.H = size[0]&^1, size[1]&^1 // encoders want even sizes
		}
	}
	if mode == "mirror" {
		logx.OKf("display", "mirroring %s (%dx%d)", name, d.W, d.H)
		d.output = name
		return nil
	}
	if d.capsSized() {
		// Mutter makes the monitor once the stream's format is agreed, so it
		// may not exist yet: settle names, places and maps it then.
		d.want, d.output = name, name
		return nil
	}
	if d.portalOut {
		d.want, d.output = name, name
		if name == "" {
			logx.Warnf("display", "could not tell the virtual display's name: -pos and -input will not work")
			return nil
		}
		logx.OKf("display", "streaming %s (%dx%d)", name, d.W, d.H)
		if p, ok := d.comp.(compositor.PortalOutput); ok {
			spec := d.spec
			spec.W, spec.H = d.W, d.H // the size the portal made
			if err := p.PlaceOutput(name, spec); err != nil {
				logx.Warnf("display", "placing %s: %v", name, err)
			}
		}
		return nil
	}
	if name != "" && name != d.want {
		return fmt.Errorf("the share picker returned %s, not %s: run again and choose %s", name, d.want, d.want)
	}
	d.output = d.want
	return nil
}

// capsSized reports whether the portal-made output takes the size smon asks
// for in the capture caps, rather than one picked in the share dialog.
func (d *Display) capsSized() bool {
	c, ok := d.comp.(compositor.CapsSizedOutput)
	return ok && d.portalOut && c.CapsSized()
}

// propPair reads a D-Bus (ii) stream property such as size or position.
func propPair(props map[string]dbus.Variant, key string) ([2]int, bool) {
	var p struct{ A, B int32 }
	v, ok := props[key]
	if !ok || v.Store(&p) != nil {
		return [2]int{}, false
	}
	return [2]int{int(p.A), int(p.B)}, true
}

// findOutput names the captured output when the portal sends no mapping_id
// (Plasma before 6.8, xdg-desktop-portal-wlr before 0.9): the output that
// appeared since New for a portal-made one, else the output at the stream's
// position. It returns "" when neither tells.
func (d *Display) findOutput(props map[string]dbus.Variant) string {
	if d.comp == nil {
		return ""
	}
	outs, err := d.comp.Outputs()
	if err != nil {
		return ""
	}
	if d.portalOut {
		return newSince(d.before, outs)
	}
	pos, ok := propPair(props, "position")
	if !ok {
		return ""
	}
	for _, o := range outs {
		if o.Enabled && o.Position.X == pos[0] && o.Position.Y == pos[1] {
			return o.Name
		}
	}
	return ""
}

// encoderTrial is how long a pipeline must run before its encoder counts as
// working: an earlier failure makes the next run test the encoders again.
const encoderTrial = 10 * time.Second

// Pipeline starts capturing the virtual output, scaling it to w x h at fps,
// encoding it in the display's codec with a keyframe every gop frames, then
// running tail. kbps 0 picks the bitrate for the size (gst.AutoKbps). It runs in this process so callers can force keyframes and
// change the bitrate while it plays.
func (d *Display) Pipeline(kbps, w, h, fps, gop int, tail string) (*gst.Pipeline, error) {
	src, closeSrc, err := d.source()
	if err != nil {
		return nil, err
	}
	codec := d.codec()
	if kbps <= 0 { // auto: for the size actually sent
		kbps = gst.AutoKbps(codec, w, h, fps)
	}
	enc, encName := gst.Encoder(codec, w, h, fps, kbps, gop)
	p := fmt.Sprintf("%s ! %s ! %s ! %s", src, enc, codec.Encoded(), tail)
	g, err := gst.Start(p)
	if err != nil {
		gst.ForgetEncoder(codec, w, h) // maybe a saved encoder that no longer works
		closeSrc()
		return nil, err
	}
	g.Encoder = encName
	if d.capsSized() {
		d.settleOnce.Do(func() { go d.settle() })
	}
	started := time.Now()
	go func() {
		if err := g.Wait(); err != nil && time.Since(started) < encoderTrial {
			gst.ForgetEncoder(codec, w, h)
		}
		closeSrc()
	}()
	d.AtClose(g.Stop) // Ctrl-C: stop capturing before the output and portal go away
	return g, nil
}

// source is the capture elements a pipeline starts with, and what to close
// once that pipeline is down.
func (d *Display) source() (string, func(), error) {
	if d.direct != nil {
		src, err := d.direct.Source(d.Output(), d.FPS)
		return src, func() {}, err
	}
	// pipewiresrc takes its own copy of the portal fd; ours is closed once the
	// pipeline is down, so every pipeline (one per Miracast session) starts
	// from the open original.
	fd, err := unix.FcntlInt(d.fd.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return "", nil, err
	}
	src := fmt.Sprintf("pipewiresrc fd=%d path=%d keepalive-time=%d always-copy=true do-timestamp=true", fd, d.node, 1000/d.FPS)
	if d.capsSized() { // the virtual monitor becomes whatever size we ask for
		src += fmt.Sprintf(" ! video/x-raw,width=%d,height=%d", d.W, d.H)
	}
	return src, func() { unix.Close(fd) }, nil
}

// codec is what the display encodes to.
func (d *Display) codec() *gst.Codec {
	if d.Codec == nil {
		return gst.H264
	}
	return d.Codec
}

// RTP streams the display as RTP in its codec (one access unit per marker bit) to a
// localhost UDP socket and returns that socket.
func (d *Display) RTP(kbps, mtu, gop int) (*net.UDPConn, *gst.Pipeline, error) {
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, nil, err
	}
	_ = udp.SetReadBuffer(4 << 20) // best effort: the kernel caps it
	g, err := d.RTPTo(udp, kbps, mtu, gop)
	if err != nil {
		udp.Close()
		return nil, nil, err
	}
	return udp, g, nil
}

// RTPTo streams the display as RTP to udp, a socket RTP made: a new pipeline
// for the same viewers, after Resize. Each pipeline's RTP has its own SSRC.
func (d *Display) RTPTo(udp *net.UDPConn, kbps, mtu, gop int) (*gst.Pipeline, error) {
	tail := fmt.Sprintf("%s ! udpsink host=127.0.0.1 port=%d sync=false",
		d.codec().Payloader(96, mtu), udp.LocalAddr().(*net.UDPAddr).Port)
	return d.Pipeline(kbps, d.W, d.H, d.FPS, gop, tail)
}

// Scale is the output scale.
func (d *Display) Scale() float64 { return d.spec.Scale }

// CanResize reports whether Resize works here: a virtual output smon made,
// on a compositor that can change its mode while it is shared.
func (d *Display) CanResize() bool {
	_, ok := d.comp.(compositor.ResizableOutput)
	return ok && d.virtual && !d.portalOut && d.want != ""
}

// Resize gives the virtual output w x h pixels, at the same scale and
// placement (to turn it between landscape and portrait). The running capture
// follows; a pipeline started after it encodes the new size. The input
// devices stay as they are: they report positions relative to the output.
// Not safe to call while another goroutine starts a pipeline.
func (d *Display) Resize(w, h int) error { return d.ResizeScaled(w, h, d.spec.Scale) }

// ResizeScaled is Resize that also sets the output scale.
func (d *Display) ResizeScaled(w, h int, scale float64) error {
	if !d.CanResize() {
		return errors.New("this monitor can't change size while it runs")
	}
	spec := d.spec
	spec.W, spec.H, spec.Scale = w, h, scale
	if err := d.comp.(compositor.ResizableOutput).ResizeOutput(d.want, spec); err != nil {
		return err
	}
	d.spec, d.W, d.H = spec, w, h
	return nil
}
