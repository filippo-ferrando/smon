package compositor

// X11, through xrandr and xinput. X has no ScreenCast portal for a monitor
// smon makes, so smon captures the screen itself (DirectCapture, with
// ximagesrc).
//
// Mirror always works. Extend is experimental and takes one of two routes:
//   - a VIRTUAL head (the intel driver, or modesetting with Option
//     "VirtualHeads" in xorg.conf): a real output that gets a mode, the way a
//     plugged-in monitor would;
//   - otherwise a RandR monitor with no output behind it: smon grows the
//     screen and declares a monitor (xrandr --setmonitor) on the new area.
//     Window managers that follow RandR monitors treat it as a screen; X still
//     draws there, which is all ximagesrc needs.

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"smon/internal/config"
	"smon/internal/logx"
	"smon/internal/touch"
)

type x11 struct{}

// x11Stale clears a crashed run's outputs, once per run.
var x11Stale sync.Once

func (*x11) Name() string { return "x11" }

var monitorLine = regexp.MustCompile(`^\s*\d+:\s+([+*]*)(\S+)\s+(\d+)/\d+x(\d+)/\d+\+(-?\d+)\+(-?\d+)`)

// parseMonitors reads `xrandr --listmonitors`, the primary monitor first.
func parseMonitors(out string) []Output {
	var outs []Output
	for l := range strings.SplitSeq(out, "\n") {
		m := monitorLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		o := Output{Name: m[2], Enabled: true}
		o.Logical.Width, _ = strconv.Atoi(m[3])
		o.Logical.Height, _ = strconv.Atoi(m[4])
		o.Position.X, _ = strconv.Atoi(m[5])
		o.Position.Y, _ = strconv.Atoi(m[6])
		if strings.Contains(m[1], "*") {
			outs = append([]Output{o}, outs...)
		} else {
			outs = append(outs, o)
		}
	}
	return outs
}

func (*x11) Outputs() ([]Output, error) {
	out, err := exec.Command("xrandr", "--listmonitors").Output()
	if err != nil {
		return nil, fmt.Errorf("xrandr --listmonitors: %w", err)
	}
	return parseMonitors(string(out)), nil
}

func (x *x11) Primary() (string, error) {
	outs, err := x.Outputs()
	if err != nil {
		return "", err
	}
	if len(outs) == 0 {
		return "", fmt.Errorf("xrandr lists no monitor")
	}
	return outs[0].Name, nil
}

func (x *x11) Source(name string, fps int) (string, error) {
	outs, err := x.Outputs()
	if err != nil {
		return "", err
	}
	for _, o := range outs {
		if o.Name == name {
			return fmt.Sprintf("ximagesrc display-name=%s use-damage=false show-pointer=true startx=%d starty=%d endx=%d endy=%d ! video/x-raw,framerate=%d/1",
				os.Getenv("DISPLAY"), o.Position.X, o.Position.Y, o.Position.X+o.Logical.Width-1, o.Position.Y+o.Logical.Height-1, fps), nil
		}
	}
	return "", fmt.Errorf("no monitor %s in xrandr", name)
}

// parseScreen reads the current screen size from `xrandr --query`, and the
// VIRTUAL heads that are free.
func parseScreen(query string) (w, h int, free []string) {
	for l := range strings.SplitSeq(query, "\n") {
		if strings.HasPrefix(l, "Screen ") {
			if _, cur, ok := strings.Cut(l, "current "); ok {
				fmt.Sscanf(cur, "%d x %d", &w, &h)
			}
		}
		if f := strings.Fields(l); len(f) >= 2 && strings.HasPrefix(f[0], "VIRTUAL") && f[1] == "disconnected" && !strings.Contains(l, "+") {
			free = append(free, f[0])
		}
	}
	return w, h, free
}

// modeline is a mode for w x h at fps. A virtual head shows nothing, so the
// timings only need to be valid.
func modeline(name string, w, h, fps int) []string {
	clock := float64((w+160)*(h+30)*fps) / 1e6
	return []string{
		name, strconv.FormatFloat(clock, 'f', 2, 64),
		strconv.Itoa(w), strconv.Itoa(w + 48), strconv.Itoa(w + 80), strconv.Itoa(w + 160),
		strconv.Itoa(h), strconv.Itoa(h + 3), strconv.Itoa(h + 8), strconv.Itoa(h + 30), "+hsync", "-vsync",
	}
}

func xrandr(args ...string) error {
	if out, err := exec.Command("xrandr", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("xrandr %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (x *x11) CreateOutput(spec OutputSpec) (string, error) {
	x11Stale.Do(func() { // left over from a crash
		for name := range x11State() {
			x.DestroyOutput(name)
		}
	})
	if spec.Scaled() {
		logx.Warnf("x11", "X11 has no per-monitor scale: -scale ignored (set the desktop's DPI instead)")
	}
	query, err := exec.Command("xrandr", "--query").Output()
	if err != nil {
		return "", fmt.Errorf("xrandr: %w", err)
	}
	pos := spec.Pos
	if pos == "" {
		pos = "right"
	}
	sw, sh, free := parseScreen(string(query))
	if len(free) > 0 {
		head, mode := free[0], fmt.Sprintf("smon-%dx%d-%d", spec.W, spec.H, spec.FPS)
		primary, err := x.Primary()
		if err != nil {
			return "", err
		}
		_ = xrandr(append([]string{"--newmode"}, modeline(mode, spec.W, spec.H, spec.FPS)...)...) // fails if it exists: fine
		if err := xrandr("--addmode", head, mode); err != nil {
			return "", err
		}
		rel := map[string]string{"right": "--right-of", "left": "--left-of", "above": "--above", "below": "--below"}[pos]
		if rel == "" {
			return "", fmt.Errorf("bad -pos %q (right|left|above|below)", pos)
		}
		saveX11State(head, "head "+mode)
		if err := xrandr("--output", head, "--mode", mode, rel, primary); err != nil {
			x.DestroyOutput(head)
			return "", err
		}
		logx.Infof("x11", "extending onto the virtual head %s", head)
		return head, nil
	}

	// No virtual head: a RandR monitor on new screen area. X coordinates start
	// at 0, so only right and below can grow the screen.
	if pos == "left" || pos == "above" {
		logx.Warnf("x11", "-pos %s needs a VIRTUAL head on X11; placing it right", pos)
		pos = "right"
	}
	outs, err := x.Outputs()
	if err != nil {
		return "", err
	}
	px, py, _, err := placeXY(outs, "", pos, spec.W, spec.H)
	if err != nil {
		return "", err
	}
	px, py = max(px, 0), max(py, 0)
	name := spec.name()
	saveX11State(name, "monitor")
	if err := xrandr("--fb", fmt.Sprintf("%dx%d", max(sw, px+spec.W), max(sh, py+spec.H))); err != nil {
		x.DestroyOutput(name)
		return "", fmt.Errorf("%w (an xorg.conf with Option \"VirtualHeads\" \"1\" gives smon a real virtual output instead)", err)
	}
	mm := func(px int) int { return px * 254 / 960 } // 96 dpi
	if err := xrandr("--setmonitor", name, fmt.Sprintf("%d/%dx%d/%d+%d+%d", spec.W, mm(spec.W), spec.H, mm(spec.H), px, py), "none"); err != nil {
		x.DestroyOutput(name)
		return "", err
	}
	logx.Warnf("x11", "no VIRTUAL head: %s is a RandR monitor on extra screen area (experimental; your window manager must follow RandR monitors)", name)
	return name, nil
}

func (x *x11) DestroyOutput(name string) {
	kind := x11State()[name]
	defer saveX11State(name, "")
	if mode, ok := strings.CutPrefix(kind, "head "); ok {
		_ = xrandr("--output", name, "--off")
		_ = xrandr("--delmode", name, mode)
		_ = xrandr("--rmmode", mode)
		return
	}
	_ = xrandr("--delmonitor", name)
	// Shrink the screen back to the monitors left.
	outs, err := x.Outputs()
	if err != nil {
		return
	}
	w, h := 0, 0
	for _, o := range outs {
		w, h = max(w, o.Position.X+o.Logical.Width), max(h, o.Position.Y+o.Logical.Height)
	}
	if w > 0 && h > 0 {
		_ = xrandr("--fb", fmt.Sprintf("%dx%d", w, h))
	}
}

// ResizeOutput implements ResizableOutput by making the output again at the
// new size, in the same place.
func (x *x11) ResizeOutput(name string, spec OutputSpec) error {
	x.DestroyOutput(name)
	spec.Name = name
	got, err := x.CreateOutput(spec)
	if err == nil && got != name {
		x.DestroyOutput(got)
		return fmt.Errorf("%s came back as %s", name, got)
	}
	return err
}

func (*x11) WatchLayout(string, chan struct{}) {}

// MapInput confines device dev to output with its coordinate transformation
// matrix, which works for RandR monitors too (xinput map-to-output does not).
func (x *x11) MapInput(dev touch.Device, output string) error {
	outs, err := x.Outputs()
	if err != nil {
		return err
	}
	query, err := exec.Command("xrandr", "--query").Output()
	if err != nil {
		return err
	}
	sw, sh, _ := parseScreen(string(query))
	var o *Output
	for i := range outs {
		if outs[i].Name == output {
			o = &outs[i]
		}
	}
	if o == nil || sw == 0 || sh == 0 {
		return fmt.Errorf("no monitor %s to map %s to", output, dev.Name)
	}
	m := ctm(*o, sw, sh)
	for range 20 { // the X server picks a new device up within a moment
		names := xinputDevices(dev.Name)
		for _, n := range names {
			if out, err := exec.Command("xinput", append([]string{"set-prop", n, "Coordinate Transformation Matrix"}, m...)...).CombinedOutput(); err != nil {
				return fmt.Errorf("xinput set-prop %s: %v: %s", n, err, out)
			}
		}
		if len(names) > 0 {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("the X server never listed the input device %q", dev.Name)
}

func (*x11) UnmapInput(touch.Device) {} // the device is gone with its matrix

// ctm is the coordinate transformation matrix that maps a device's whole
// range onto o, on a screen of sw x sh.
func ctm(o Output, sw, sh int) []string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
	return []string{
		f(float64(o.Logical.Width) / float64(sw)), "0", f(float64(o.Position.X) / float64(sw)),
		"0", f(float64(o.Logical.Height) / float64(sh)), f(float64(o.Position.Y) / float64(sh)),
		"0", "0", "1",
	}
}

// xinputDevices lists the X input devices named name, or name plus a
// suffix (the pen's stylus and eraser).
func xinputDevices(name string) []string {
	out, err := exec.Command("xinput", "list", "--name-only").Output()
	if err != nil {
		return nil
	}
	var names []string
	for l := range strings.SplitSeq(string(out), "\n") {
		if l = strings.TrimSpace(l); l == name || strings.HasPrefix(l, name+" ") {
			names = append(names, l)
		}
	}
	return names
}

// x11State is what smon made, so a crashed run's leftovers can be removed:
// output name -> "monitor", or "head <mode>".
func x11State() map[string]string {
	m := map[string]string{}
	f, err := os.Open(filepath.Join(config.Dir(), "x11-outputs"))
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if name, kind, ok := strings.Cut(sc.Text(), "\t"); ok {
			m[name] = kind
		}
	}
	return m
}

// saveX11State records output name as kind, or forgets it when kind is "".
func saveX11State(name, kind string) {
	m := x11State()
	if kind == "" {
		delete(m, name)
	} else {
		m[name] = kind
	}
	var b strings.Builder
	for n, k := range m {
		fmt.Fprintf(&b, "%s\t%s\n", n, k)
	}
	_ = os.MkdirAll(config.Dir(), 0o700)
	_ = os.WriteFile(filepath.Join(config.Dir(), "x11-outputs"), []byte(b.String()), 0o600)
}
