// Command smon-tray puts smon in the system tray (StatusNotifierItem): share
// to a browser or over USB, cast to a receiver, see who is watching, change
// settings and run diagnostics, without a terminal. It runs smon itself and
// follows it through smon's event pipe (SMON_EVENTS).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"
	"rsc.io/qr"
)

// receiver is one entry of `smon list -json`.
type receiver struct {
	Kind, Name, Detail, Target, Latency string
}

// viewer is a device watching a monitor, from smon's viewer events.
type viewer struct {
	device  string
	monitor int
}

// tray is the menu and what it shows. mu guards the state below the menu.
type tray struct {
	n *notifier

	status, web, usb, castTo, rescan, viewersMenu, copyURL, showQR, newURL, stop *systray.MenuItem
	castSlots, viewerSlots                                                       []*systray.MenuItem

	mu        sync.Mutex
	set       settings
	cur       *child
	cmd       string // web, usb or cast, while running
	target    string // cast: the target
	label     string // what is running, for the status line
	url       string // web: the viewer URL, once ready
	lastErr   string
	viewers   map[string]viewer
	receivers []receiver // cast targets from the last scan
	scanning  bool
}

func main() {
	bus, err := dbus.SessionBus()
	if err != nil {
		fmt.Fprintln(os.Stderr, "smon-tray: no session D-Bus:", err)
		os.Exit(1)
	}
	var has bool
	if bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&has) != nil || !has {
		fmt.Fprintln(os.Stderr, "smon-tray: no system tray on this desktop (no StatusNotifierWatcher). On GNOME, install the AppIndicator extension.")
		os.Exit(1)
	}
	t := &tray{n: newNotifier(bus), set: loadSettings(), viewers: map[string]viewer{}}
	systray.Run(t.ready, func() {})
}

// slot counts: receivers and viewers fill pre-made, hidden items.
const (
	castSlots   = 16
	viewerSlots = 8
)

func (t *tray) ready() {
	systray.SetIcon(icon(false, false))
	systray.SetTitle("smon")
	systray.SetTooltip("smon: second monitor")

	t.status = systray.AddMenuItem("Idle", "")
	t.status.Disable()
	systray.AddSeparator()
	t.web = systray.AddMenuItem("Share to a browser", "a tablet, phone or laptop on this network opens the URL")
	t.usb = systray.AddMenuItem("Share over USB", "an Android tablet plugged in, with USB debugging on")
	t.castTo = systray.AddMenuItem("Cast to", "Miracast, AirPlay and TV receivers in reach")
	for range castSlots {
		s := t.castTo.AddSubMenuItem("", "")
		s.Hide()
		t.castSlots = append(t.castSlots, s)
	}
	t.rescan = t.castTo.AddSubMenuItem("Search again", "")
	t.stop = systray.AddMenuItem("Stop", "remove the monitor and stop streaming")
	systray.AddSeparator()
	t.viewersMenu = systray.AddMenuItem("Watching: nobody", "")
	for range viewerSlots {
		s := t.viewersMenu.AddSubMenuItem("", "")
		s.Disable()
		s.Hide()
		t.viewerSlots = append(t.viewerSlots, s)
	}
	t.copyURL = systray.AddMenuItem("Copy viewer URL", "")
	t.showQR = systray.AddMenuItem("Show QR code", "scan it on the tablet or phone")
	t.newURL = systray.AddMenuItem("New viewer URL", "a new access token: old links stop working")
	systray.AddSeparator()
	t.settingsMenu()
	doctor := systray.AddMenuItem("Run diagnostics", "smon doctor: what works here, and how to fix the rest")
	logItem := systray.AddMenuItem("Show log", "")
	autostart := systray.AddMenuItemCheckbox("Start at login", "", autostartOn())
	quit := systray.AddMenuItem("Quit", "")

	on := func(it *systray.MenuItem, f func()) {
		go func() {
			for range it.ClickedCh {
				f()
			}
		}()
	}
	on(t.web, func() { t.toggle("web", "") })
	on(t.usb, func() { t.toggle("usb", "") })
	on(t.stop, func() { t.stopChild(); t.refresh() })
	on(t.rescan, t.scan)
	for i, s := range t.castSlots {
		on(s, func() {
			t.mu.Lock()
			if i >= len(t.receivers) {
				t.mu.Unlock()
				return
			}
			r := t.receivers[i]
			t.mu.Unlock()
			t.toggle("cast", r.Target)
		})
	}
	on(t.copyURL, func() { t.copy(t.viewerURL()) })
	on(t.showQR, func() { open(runtimeFile("smon-qr.png")) })
	on(t.newURL, func() { t.restart("-new-token") })
	on(doctor, t.doctor)
	on(logItem, func() { open(runtimeFile("smon.log")) })
	on(autostart, func() {
		if err := setAutostart(!autostart.Checked()); err != nil {
			t.n.send("smon: start at login", err.Error(), "")
			return
		}
		if autostart.Checked() {
			autostart.Uncheck()
		} else {
			autostart.Check()
		}
	})
	on(quit, func() { t.stopChild(); systray.Quit() })

	t.refresh()
	go t.scan()
}

// settingsMenu builds Settings: each choice applies at once, restarting smon
// if it runs.
func (t *tray) settingsMenu() {
	m := systray.AddMenuItem("Settings", "")
	type opt struct{ label, value string }
	radio := func(title string, opts []opt, get func(*settings) string, put func(*settings, string)) {
		sub := m.AddSubMenuItem(title, "")
		var items []*systray.MenuItem
		for _, o := range opts {
			items = append(items, sub.AddSubMenuItemCheckbox(o.label, "", get(&t.set) == o.value))
		}
		for i, it := range items {
			go func() {
				for range it.ClickedCh {
					t.mu.Lock()
					put(&t.set, opts[i].value)
					t.mu.Unlock()
					for j, other := range items {
						if j == i {
							other.Check()
						} else {
							other.Uncheck()
						}
					}
					t.applySettings()
				}
			}()
		}
	}
	check := func(title, tip string, field func(*settings) *bool) {
		it := m.AddSubMenuItemCheckbox(title, tip, *field(&t.set))
		go func() {
			for range it.ClickedCh {
				t.mu.Lock()
				f := field(&t.set)
				*f = !*f
				v := *f
				t.mu.Unlock()
				if v {
					it.Check()
				} else {
					it.Uncheck()
				}
				t.applySettings()
			}
		}()
	}
	radio("Mode", []opt{{"Extend: a new monitor", ""}, {"Mirror a screen", "mirror"}},
		func(s *settings) string { return s.Mode }, func(s *settings, v string) { s.Mode = v })
	radio("Monitors (browser)", []opt{{"One, shared", ""}, {"Up to 2, one per device", "2"}, {"Up to 3, one per device", "3"}},
		func(s *settings) string { return itoa(s.Monitors) }, func(s *settings, v string) { s.Monitors = atoi(v) })
	radio("Size", []opt{{"Automatic (the viewer's or TV's)", ""}, {"1280x720", "1280x720"}, {"1920x1080", "1920x1080"}, {"2560x1440", "2560x1440"}, {"2560x1600", "2560x1600"}},
		func(s *settings) string { return s.Size }, func(s *settings, v string) { s.Size = v })
	radio("Frame rate", []opt{{"Automatic", ""}, {"30 fps", "30"}, {"60 fps", "60"}},
		func(s *settings) string { return itoa(s.FPS) }, func(s *settings, v string) { s.FPS = atoi(v) })
	radio("Scale", []opt{{"Automatic", ""}, {"1", "1"}, {"1.5", "1.5"}, {"2", "2"}},
		func(s *settings) string { return ftoa(s.Scale) }, func(s *settings, v string) { fmt.Sscan(v, &s.Scale) })
	radio("Position", []opt{{"Automatic", ""}, {"Right", "right"}, {"Left", "left"}, {"Above", "above"}, {"Below", "below"}},
		func(s *settings) string { return s.Pos }, func(s *settings, v string) { s.Pos = v })
	radio("Codec (browser, USB)", []opt{{"H.264: lowest latency, every browser", ""}, {"H.265: less bandwidth", "h265"}, {"AV1: least bandwidth", "av1"}},
		func(s *settings) string { return s.Codec }, func(s *settings, v string) { s.Codec = v })
	check("Touch and pen input", "viewers (and Miracast TVs) control the shared screen", func(s *settings) *bool { return &s.Input })
	check("Keyboard input", "viewers (and Miracast TVs) can type into the desktop", func(s *settings) *bool { return &s.Keyboard })
	check("No sound", "don't add the smon sound output", func(s *settings) *bool { return &s.NoAudio })
	check("HTTPS (browser)", "needs smon's certificate on each device", func(s *settings) *bool { return &s.TLS })
	check("Android sink fix (Miracast)", "for TV boxes and projectors that connect but stay black", func(s *settings) *bool { return &s.AOSP })
}

func itoa(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func atoi(s string) int {
	var n int
	fmt.Sscan(s, &n)
	return n
}

func ftoa(f float64) string {
	if f == 0 {
		return ""
	}
	return fmt.Sprint(f)
}

// applySettings saves the settings and restarts smon with them, if it runs.
func (t *tray) applySettings() {
	t.mu.Lock()
	s := t.set
	t.mu.Unlock()
	if err := s.save(); err != nil {
		t.n.send("smon: settings not saved", err.Error(), "")
	}
	t.restart()
}

// restart runs what is running again, with extra arguments once.
func (t *tray) restart(extra ...string) {
	t.mu.Lock()
	cmd, target, running := t.cmd, t.target, t.cur != nil
	t.mu.Unlock()
	if running {
		t.run(cmd, target, extra...)
	}
}

// toggle starts cmd (to target), or stops it if that is what runs.
func (t *tray) toggle(cmd, target string) {
	t.mu.Lock()
	same := t.cur != nil && t.cmd == cmd && t.target == target
	t.mu.Unlock()
	if same {
		t.stopChild()
		t.refresh()
		return
	}
	t.run(cmd, target)
}

// run starts smon for cmd, stopping what ran before.
func (t *tray) run(cmd, target string, extra ...string) {
	t.stopChild()
	t.mu.Lock()
	args := t.set.args(cmd, target)
	t.mu.Unlock()
	if len(extra) > 0 { // flags go before a cast target
		args = slices.Insert(args, 1, extra...)
	}
	c, err := startSmon(args)
	if err != nil {
		t.n.send("smon did not start", err.Error(), "")
		return
	}
	t.mu.Lock()
	t.cur, t.cmd, t.target, t.url, t.lastErr = c, cmd, target, "", ""
	t.viewers = map[string]viewer{}
	t.label = map[string]string{"web": "Sharing to browsers", "usb": "Sharing over USB", "cast": "Casting to " + t.receiverName(target)}[cmd]
	t.mu.Unlock()
	t.refresh()
	go t.follow(c)
}

// receiverName is the name of a cast target from the last scan.
func (t *tray) receiverName(target string) string {
	for _, r := range t.receivers {
		if r.Target == target {
			return r.Name
		}
	}
	return target
}

// stopChild stops smon, if it runs, and waits for it to clean up.
func (t *tray) stopChild() {
	t.mu.Lock()
	c := t.cur
	t.cur = nil
	t.mu.Unlock()
	if c != nil {
		c.stop()
	}
}

// follow turns smon's events into notifications and menu state, until it
// exits.
func (t *tray) follow(c *child) {
	for e := range c.events {
		t.mu.Lock()
		if t.cur != c {
			t.mu.Unlock()
			continue
		}
		switch e.Event {
		case "ready":
			t.url = e.URL
			t.mu.Unlock()
			t.showReady(e.URL)
			t.refresh()
			continue
		case "viewer":
			if e.State == "connected" {
				t.viewers[e.ID] = viewer{e.Device, e.Monitor}
			} else {
				delete(t.viewers, e.ID)
			}
			t.mu.Unlock()
			if e.State == "connected" {
				t.n.send("smon: "+e.Device+" connected", fmt.Sprintf("showing monitor %d", e.Monitor), "")
			}
			t.refresh()
			continue
		case "cast":
			if e.State == "playing" {
				t.mu.Unlock()
				t.n.send("smon: "+t.labelNow(), "streaming "+e.Size, "")
				continue
			}
		case "error":
			t.lastErr = e.Msg
		}
		t.mu.Unlock()
	}
	<-c.exited
	t.mu.Lock()
	mine := t.cur == c
	if mine {
		t.cur = nil
	}
	msg := t.lastErr
	t.mu.Unlock()
	if mine && !c.stopped.Load() {
		if msg == "" && c.err != nil {
			msg = c.err.Error() + " (see Show log)"
		}
		if msg != "" {
			t.n.send("smon stopped", msg, "", action{"doctor", "Run diagnostics", t.doctor}, action{"log", "Show log", func() { open(runtimeFile("smon.log")) }})
		}
	}
	t.refresh()
}

func (t *tray) labelNow() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.label
}

// showReady shows the viewer URL as a notification with its QR code.
func (t *tray) showReady(url string) {
	png := ""
	if code, err := qr.Encode(url, qr.L); err == nil {
		code.Scale = 8
		if os.WriteFile(runtimeFile("smon-qr.png"), code.PNG(), 0o600) == nil {
			png = runtimeFile("smon-qr.png")
		}
	}
	t.n.send("smon: monitor ready", "open "+url+" on the tablet, or scan the QR code", png,
		action{"copy", "Copy URL", func() { t.copy(url) }},
		action{"qr", "Show QR code", func() { open(png) }},
	)
}

func (t *tray) viewerURL() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.url
}

// copy puts s on the clipboard.
func (t *tray) copy(s string) {
	if s == "" {
		return
	}
	cmd := exec.Command("wl-copy")
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		cmd = exec.Command("xclip", "-selection", "clipboard")
	}
	cmd.Stdin = strings.NewReader(s)
	if err := cmd.Run(); err != nil {
		t.n.send("smon: copy failed", "install wl-clipboard (or xclip on X11): "+err.Error(), "")
	}
}

// open opens a file or URL with the desktop's default program.
func open(target string) {
	if target != "" {
		_ = exec.Command("xdg-open", target).Start()
	}
}

// scan fills Cast to with `smon list -json`.
func (t *tray) scan() {
	t.mu.Lock()
	if t.scanning {
		t.mu.Unlock()
		return
	}
	t.scanning = true
	t.mu.Unlock()
	t.castTo.SetTitle("Cast to (searching…)")
	out, err := exec.Command(smonPath(), "list", "-json").Output()
	var res struct{ Receivers []receiver }
	if err == nil {
		err = json.Unmarshal(out, &res)
	}
	var rs []receiver
	for _, r := range res.Receivers {
		if r.Target != "" { // smon web and smon usb have their own items
			rs = append(rs, r)
		}
	}
	t.mu.Lock()
	t.receivers, t.scanning = rs, false
	t.mu.Unlock()
	if err != nil {
		t.n.send("smon: search failed", err.Error(), "")
	}
	t.refresh()
}

// refresh brings the menu and icon in line with the state.
func (t *tray) refresh() {
	t.mu.Lock()
	defer t.mu.Unlock()
	running := t.cur != nil
	sharing := func(cmd, target string) bool { return running && t.cmd == cmd && t.target == target }

	status := "Idle"
	if running {
		status = t.label
		if t.url != "" {
			status += ": " + t.url
		}
	}
	t.status.SetTitle(status)
	systray.SetIcon(icon(running, len(t.viewers) > 0))
	systray.SetTooltip("smon: " + strings.ToLower(status[:1]) + status[1:])

	title := map[bool]string{true: "Stop sharing to browsers", false: "Share to a browser"}
	t.web.SetTitle(title[sharing("web", "")])
	title = map[bool]string{true: "Stop sharing over USB", false: "Share over USB"}
	t.usb.SetTitle(title[sharing("usb", "")])
	enable(t.stop, running)

	for i, s := range t.castSlots {
		if i >= len(t.receivers) {
			s.Hide()
			continue
		}
		r := t.receivers[i]
		label := r.Name + " (" + r.Kind + ")"
		if sharing("cast", r.Target) {
			label = "Stop casting to " + r.Name
		}
		s.SetTitle(label)
		s.SetTooltip(r.Detail)
		s.Show()
	}
	switch {
	case t.scanning:
		t.castTo.SetTitle("Cast to (searching…)")
	case len(t.receivers) == 0:
		t.castTo.SetTitle("Cast to (none found)")
	default:
		t.castTo.SetTitle(fmt.Sprintf("Cast to (%d found)", len(t.receivers)))
	}

	ids := make([]string, 0, len(t.viewers))
	for id := range t.viewers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for i, s := range t.viewerSlots {
		if i >= len(ids) {
			s.Hide()
			continue
		}
		v := t.viewers[ids[i]]
		s.SetTitle(fmt.Sprintf("%s, monitor %d", v.device, v.monitor))
		s.Show()
	}
	switch len(ids) {
	case 0:
		t.viewersMenu.SetTitle("Watching: nobody")
	case 1:
		t.viewersMenu.SetTitle("Watching: " + t.viewers[ids[0]].device)
	default:
		t.viewersMenu.SetTitle(fmt.Sprintf("Watching: %d devices", len(ids)))
	}
	enable(t.viewersMenu, len(ids) > 0)
	enable(t.copyURL, t.url != "")
	enable(t.showQR, t.url != "")
	enable(t.newURL, running && t.cmd == "web")
}

func enable(it *systray.MenuItem, on bool) {
	if on {
		it.Enable()
	} else {
		it.Disable()
	}
}

// doctor runs smon doctor, sums it up in a notification, and offers the
// full report.
func (t *tray) doctor() {
	out, _ := exec.Command(smonPath(), "doctor").Output() // exits 1 when something failed
	report := runtimeFile("smon-doctor.txt")
	_ = os.WriteFile(report, out, 0o600)
	var fails, warns []string
	for l := range bytes.Lines(out) {
		s := strings.TrimSpace(string(l))
		switch {
		case strings.HasPrefix(s, "✗"):
			fails = append(fails, strings.TrimSpace(s[len("✗"):]))
		case strings.HasPrefix(s, "!"):
			warns = append(warns, strings.TrimSpace(s[1:]))
		}
	}
	summary, body := "smon doctor: all good", "everything smon needs is here"
	switch {
	case len(fails) > 0:
		summary, body = fmt.Sprintf("smon doctor: %d problem(s)", len(fails)), strings.Join(fails, "\n")
	case len(warns) > 0:
		summary, body = fmt.Sprintf("smon doctor: %d note(s)", len(warns)), strings.Join(warns, "\n")
	}
	t.n.send(summary, body, "", action{"report", "Open full report", func() { open(report) }})
}

// autostartFile is the XDG autostart entry that starts the tray at login.
func autostartFile() string {
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "autostart", "smon-tray.desktop")
}

func autostartOn() bool {
	_, err := os.Stat(autostartFile())
	return err == nil
}

// setAutostart writes or removes the autostart entry.
func setAutostart(on bool) error {
	if !on {
		err := os.Remove(autostartFile())
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(autostartFile()), 0o755); err != nil {
		return err
	}
	entry := "[Desktop Entry]\nType=Application\nName=smon\nComment=Second monitor in the system tray\nExec=" + exe + "\nIcon=video-display\nX-GNOME-Autostart-enabled=true\n"
	return os.WriteFile(autostartFile(), []byte(entry), 0o644)
}
