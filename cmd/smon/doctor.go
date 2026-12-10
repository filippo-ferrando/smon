package main

// smon doctor: what works on this machine, and what to do about what doesn't.
// It only reads; it never changes anything.

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"smon/internal/cast"
	"smon/internal/compositor"
	"smon/internal/gst"
	"smon/internal/logx"
)

// check is one line of the report.
type check struct {
	Group  string `json:"group"`
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn or fail
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

type report []check

func (r *report) add(group, name, status, detail, fix string) {
	*r = append(*r, check{group, name, status, detail, fix})
}

// doctor runs every check and prints them; the exit code is 1 if any failed.
func doctor(o options) int {
	var r report
	checkDesktop(&r, o)
	checkEncoding(&r)
	checkAudioInput(&r)
	checkNetwork(&r, o)
	checkMiracast(&r)
	checkReceivers(&r)

	failed := 0
	for _, c := range r {
		if c.Status == "fail" {
			failed++
		}
	}
	if o.json {
		_ = json.NewEncoder(os.Stdout).Encode(r)
	} else {
		group := ""
		for _, c := range r {
			if c.Group != group {
				group = c.Group
				fmt.Printf("\n%s\n", logx.Bold(os.Stdout, group))
			}
			mark := map[string]string{"ok": "✓", "warn": "!", "fail": "✗"}[c.Status]
			line := fmt.Sprintf("  %s %s", mark, c.Name)
			if c.Detail != "" {
				line += ": " + c.Detail
			}
			fmt.Println(line)
			if c.Fix != "" {
				fmt.Println("      → " + c.Fix)
			}
		}
		fmt.Println()
	}
	if failed > 0 {
		return 1
	}
	return 0
}

// portalBackend and tool are what each compositor backend needs.
var (
	portalBackend = map[string]string{"umbriel": "umbriel", "hyprland": "hyprland", "sway": "wlr", "labwc": "wlr", "kde": "kde", "gnome": "gnome"}
	compTool      = map[string]string{"umbriel": "umbriel", "hyprland": "hyprctl", "sway": "swaymsg", "labwc": "wlr-randr", "kde": "kscreen-doctor", "x11": "xrandr"}
)

func checkDesktop(r *report, o options) {
	const g = "Desktop"
	comp, err := compositor.Detect(o.compositor)
	if err != nil {
		r.add(g, "compositor", "fail", err.Error(), "run smon inside a supported Wayland session, or pass -compositor")
		return
	}
	name := comp.Name()
	r.add(g, "compositor", "ok", name, "")
	if t := compTool[name]; t != "" {
		if _, err := exec.LookPath(t); err != nil {
			r.add(g, t, "fail", "not on PATH", "install "+t)
		}
	}
	if b := portalBackend[name]; b != "" {
		if _, err := os.Stat("/usr/share/xdg-desktop-portal/portals/" + b + ".portal"); err != nil {
			r.add(g, "screen-share portal", "fail", "xdg-desktop-portal-"+b+" not installed", "install xdg-desktop-portal-"+b)
		} else {
			r.add(g, "screen-share portal", "ok", "xdg-desktop-portal-"+b, "")
		}
	}
	if name == "x11" {
		if !gst.HasElement("ximagesrc") {
			r.add(g, "ximagesrc", "fail", "GStreamer element missing: no X11 capture", "install gst-plugins-good")
		}
		if _, err := exec.LookPath("xinput"); err != nil {
			r.add(g, "xinput", "warn", "not installed: -input can't be mapped to the monitor", "install xorg-xinput")
		}
		r.add(g, "extend on X11", "ok", "experimental: a VIRTUAL head if the driver has one, else a RandR monitor on extra screen area", "")
	} else if bus, err := dbus.SessionBus(); err != nil {
		r.add(g, "session D-Bus", "fail", err.Error(), "")
	} else {
		v, err := bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
			GetProperty("org.freedesktop.portal.ScreenCast.AvailableSourceTypes")
		switch {
		case err != nil:
			r.add(g, "ScreenCast portal", "fail", err.Error(), "start xdg-desktop-portal (it is D-Bus activated; check `journalctl --user -u xdg-desktop-portal`)")
		case (name == "kde" || name == "gnome") && v.Value().(uint32)&4 == 0:
			r.add(g, "ScreenCast portal", "fail", "no virtual-monitor source", "extend needs Plasma 6 / a recent GNOME; -mode mirror still works")
		default:
			r.add(g, "ScreenCast portal", "ok", "", "")
		}
	}
	if bus, err := dbus.SessionBus(); err == nil {
		var tray bool
		if bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&tray) == nil && tray {
			r.add(g, "system tray", "ok", "smon-tray can run", "")
		} else {
			r.add(g, "system tray", "warn", "no StatusNotifierWatcher: smon-tray has nowhere to show", "on GNOME install the AppIndicator extension; elsewhere a bar with a tray (waybar, Noctalia, ...)")
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pipewire-0")); err != nil {
		r.add(g, "PipeWire", "fail", "not running", "start pipewire (systemctl --user start pipewire)")
	} else {
		r.add(g, "PipeWire", "ok", "", "")
	}
}

func checkEncoding(r *report) {
	const g = "Encoding"
	for _, el := range []string{"pipewiresrc", "videoconvert", "videoscale", "videorate", "h264parse", "opusenc", "pulsesrc"} {
		if !gst.HasElement(el) {
			r.add(g, el, "fail", "GStreamer element missing", "install the GStreamer plugins listed in docs/installation.md")
		}
	}
	for _, c := range []*gst.Codec{gst.H264, gst.H265, gst.AV1} {
		encs := gst.Encoders(c)
		switch {
		case len(encs) == 0 && c == gst.H264:
			r.add(g, "H.264 encoder", "fail", "none", "install gst-plugins-ugly (x264enc) or gst-plugin-va with a VA-API driver")
		case len(encs) == 0:
			r.add(g, c.Name+" encoder", "warn", "none: -codec "+c.Name+" unavailable", "")
		case !strings.HasPrefix(encs[0], "va"):
			r.add(g, c.Name+" encoder", "ok", strings.Join(encs, ", ")+" (software only: a VA-API driver cuts latency and CPU)", "")
		default:
			r.add(g, c.Name+" encoder", "ok", strings.Join(encs, ", "), "")
		}
	}
}

func checkAudioInput(r *report) {
	const g = "Audio and input"
	if err := exec.Command("pactl", "info").Run(); err != nil {
		r.add(g, "PulseAudio API", "warn", "pactl info failed: no smon sound output", "install pipewire-pulse and libpulse")
	} else {
		r.add(g, "PulseAudio API", "ok", "", "")
	}
	if unix.Access("/dev/uinput", unix.W_OK) != nil {
		r.add(g, "/dev/uinput", "warn", "not writable: -input and -keyboard won't work", "install packaging/arch/60-smon-uinput.rules to /etc/udev/rules.d/, then `sudo udevadm trigger`")
	} else {
		r.add(g, "/dev/uinput", "ok", "touch, pen and keyboard input available", "")
	}
}

func checkNetwork(r *report, o options) {
	const g = "Browser viewers (smon web)"
	_, port, _ := net.SplitHostPort(o.addr)
	switch fw := firewall(); fw {
	case "firewalld":
		open := true
		for _, proto := range []string{"tcp", "udp"} {
			out, _ := exec.Command("firewall-cmd", "--query-port="+port+"/"+proto).Output()
			if strings.TrimSpace(string(out)) != "yes" {
				open = false
			}
		}
		if open {
			r.add(g, "firewall", "ok", "firewalld: port "+port+" open", "")
		} else {
			r.add(g, "firewall", "warn", "firewalld: port "+port+" not open (or not known)", "sudo firewall-cmd --permanent --add-port="+port+"/tcp --add-port="+port+"/udp && sudo firewall-cmd --reload")
		}
	case "ufw":
		r.add(g, "firewall", "warn", "ufw is active (its rules need root to read)", "if viewers can't connect: sudo ufw allow "+port)
	default:
		r.add(g, "firewall", "ok", "none active", "")
	}
	if ips := lanIPs(); len(ips) == 0 {
		r.add(g, "LAN address", "fail", "no IPv4 address", "connect to the network the viewers are on")
	} else {
		r.add(g, "LAN address", "ok", strings.Join(ips, ", "), "")
	}
}

func checkMiracast(r *report) {
	const g = "Miracast (smon cast miracast:…)"
	if !systemBusHas("org.freedesktop.NetworkManager") {
		r.add(g, "NetworkManager", "fail", "not running", "Miracast uses NetworkManager's Wi-Fi Direct support")
		return
	}
	if err := cast.P2PReady(); err != nil {
		r.add(g, "Wi-Fi P2P device", "fail", err.Error(), "needs a Wi-Fi card and driver with P2P, and wpa_supplicant with P2P (see `iw list`)")
	} else {
		r.add(g, "Wi-Fi P2P device", "ok", "", "")
	}
	if out, err := exec.Command("iw", "list").Output(); err == nil {
		goOK, client := iwP2P(string(out))
		switch {
		case goOK && client:
			r.add(g, "driver P2P modes", "ok", "P2P-GO and P2P-client", "")
		case client:
			r.add(g, "driver P2P modes", "warn", "P2P-client only: works when the TV is group owner (most do)", "")
		default:
			r.add(g, "driver P2P modes", "fail", "no P2P in `iw list`", "this Wi-Fi card can't do Wi-Fi Direct")
		}
	}
	if out, err := exec.Command("iw", "dev").Output(); err == nil && strings.Contains(string(out), "type AP") {
		r.add(g, "hotspot", "warn", "a Wi-Fi hotspot is running", "it may take the card's only P2P group slot; stop it while casting")
	}
	if _, err := exec.LookPath("dnsmasq"); err != nil {
		r.add(g, "dnsmasq", "warn", "not installed", "NetworkManager needs it when this PC becomes group owner")
	}
	if ifc := p2pSubnetClash(); ifc != "" {
		r.add(g, "P2P subnet", "fail", ifc+" already uses 192.168.49.0/24", "Wi-Fi Direct groups use that subnet; move "+ifc+" to another one")
	}
	if firewall() == "ufw" {
		r.add(g, "firewall", "warn", "ufw is active (its rules need root to read)", "if the TV never connects: sudo ufw allow 7236/tcp (and 7239/tcp for its input)")
	}
}

func checkReceivers(r *report) {
	const g = "Other receivers"
	if _, err := exec.LookPath("adb"); err != nil {
		r.add(g, "adb", "warn", "not installed: no smon usb, no adb: targets", "install android-tools")
	} else if out, _ := exec.Command("adb", "devices").Output(); strings.Count(string(out), "\tdevice") == 0 {
		r.add(g, "adb", "ok", "installed, no device connected", "")
	} else {
		r.add(g, "adb", "ok", "device connected: `smon usb` is ready", "")
	}
	if _, err := exec.LookPath("avahi-browse"); err != nil || !systemBusHas("org.freedesktop.Avahi") {
		r.add(g, "Avahi", "warn", "avahi-browse or avahi-daemon missing: smon list finds no AirPlay or Google Cast", "install avahi and enable avahi-daemon")
	} else {
		r.add(g, "Avahi", "ok", "", "")
	}
}

// firewall names the active firewall frontend: firewalld, ufw or "".
func firewall() string {
	if systemBusHas("org.fedoraproject.FirewallD1") {
		return "firewalld"
	}
	if exec.Command("systemctl", "is-active", "--quiet", "ufw").Run() == nil {
		return "ufw"
	}
	return ""
}

// systemBusHas reports whether a service owns name on the system bus.
func systemBusHas(name string) bool {
	bus, err := dbus.SystemBus()
	if err != nil {
		return false
	}
	var has bool
	return bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&has) == nil && has
}

// iwP2P reads `iw list`: can the card be a P2P group owner, and a client?
func iwP2P(out string) (goOK, client bool) {
	return strings.Contains(out, "P2P-GO"), strings.Contains(out, "P2P-client")
}

// lanIPs lists this machine's non-loopback IPv4 addresses.
func lanIPs() []string {
	addrs, _ := net.InterfaceAddrs()
	var ips []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			ips = append(ips, n.IP.String())
		}
	}
	return ips
}

// p2pSubnetClash names a non-P2P interface inside 192.168.49.0/24, or "".
func p2pSubnetClash() string {
	_, p2p, _ := net.ParseCIDR("192.168.49.0/24")
	ifcs, _ := net.Interfaces()
	for _, ifc := range ifcs {
		if strings.HasPrefix(ifc.Name, "p2p-") {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && p2p.Contains(n.IP) {
				return ifc.Name
			}
		}
	}
	return ""
}
