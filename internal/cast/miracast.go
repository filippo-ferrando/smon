package cast

// Miracast over Wi-Fi Direct, using NetworkManager's P2P D-Bus API the same
// way gnome-network-displays does.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"os/user"
	"strings"
	"time"

	"smon/internal/logx"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/gst"

	"github.com/godbus/dbus/v5"
)

const (
	nmDest = "org.freedesktop.NetworkManager"
	nmPath = "/org/freedesktop/NetworkManager"
)

// p2pPeer is a Wi-Fi Direct peer NetworkManager has seen.
type p2pPeer struct {
	Path dbus.ObjectPath
	Name string
	MAC  string
	Port int // the sink's own RTSP port, for sinks that wait to be dialled

	Maker, Model string
	Strength     int // signal, percent
}

// p2pDevice returns NetworkManager's Wi-Fi P2P device.
func p2pDevice(bus *dbus.Conn) (dbus.BusObject, error) {
	var devs []dbus.ObjectPath
	if err := bus.Object(nmDest, nmPath).Call(nmDest+".GetDevices", 0).Store(&devs); err != nil {
		return nil, fmt.Errorf("NetworkManager: %w", err)
	}
	for _, d := range devs {
		o := bus.Object(nmDest, d)
		if t, err := o.GetProperty(nmDest + ".Device.DeviceType"); err == nil && t.Value().(uint32) == 30 { // NM_DEVICE_TYPE_WIFI_P2P
			return o, nil
		}
	}
	return nil, errors.New("no Wi-Fi P2P device in NetworkManager")
}

// wfdSink parses the WFD IE device-information subelement: whether the
// peer is a sink, and its RTSP port.
func wfdSink(ies []byte) (sink bool, port int) {
	for len(ies) >= 3 {
		id, n := ies[0], int(ies[1])<<8|int(ies[2])
		if len(ies) < 3+n {
			return false, 0
		}
		if id == 0 && n >= 2 {
			typ := ies[4] & 0x03 // 0 source, 1 primary sink, 2 secondary sink, 3 dual role
			port = wfdPort
			if n >= 4 {
				if p := int(ies[5])<<8 | int(ies[6]); p > 0 {
					port = p
				}
			}
			return typ == 1 || typ == 3, port
		}
		ies = ies[3+n:]
	}
	return false, 0
}

// findMiracast scans for Wi-Fi Display sinks for the given duration.
func findMiracast(bus *dbus.Conn, scan time.Duration) ([]p2pPeer, error) {
	dev, err := p2pDevice(bus)
	if err != nil {
		return nil, err
	}
	if err := dev.Call(nmDest+".Device.WifiP2P.StartFind", 0, map[string]dbus.Variant{"timeout": dbus.MakeVariant(int32(scan.Seconds()) + 1)}).Err; err != nil {
		return nil, fmt.Errorf("StartFind: %w", err)
	}
	time.Sleep(scan)
	defer dev.Call(nmDest+".Device.WifiP2P.StopFind", 0)

	v, err := dev.GetProperty(nmDest + ".Device.WifiP2P.Peers")
	if err != nil {
		return nil, err
	}
	var peers []p2pPeer
	for _, path := range v.Value().([]dbus.ObjectPath) {
		o := bus.Object(nmDest, path)
		ies, _ := o.GetProperty(nmDest + ".WifiP2PPeer.WfdIEs")
		b, _ := ies.Value().([]byte)
		sink, port := wfdSink(b)
		if !sink {
			continue
		}
		str := func(prop string) string {
			v, _ := o.GetProperty(nmDest + ".WifiP2PPeer." + prop)
			s, _ := v.Value().(string)
			return s
		}
		strength, _ := o.GetProperty(nmDest + ".WifiP2PPeer.Strength")
		pct, _ := strength.Value().(byte)
		peers = append(peers, p2pPeer{
			Path: path, Name: str("Name"), MAC: str("HwAddress"), Port: port,
			Maker: str("Manufacturer"), Model: str("Model"), Strength: int(pct),
		})
	}
	return peers, nil
}

// castMiracast connects to the Wi-Fi Display sink named target (name or MAC)
// over Wi-Fi Direct and streams to it until either side stops.
// opts adds the Android fix and the TV's input (UIBC).
func castMiracast(d *display.Display, target string, kbps int, snd *audio.Audio, opts Options) error {
	bus, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	peer, err := findPeer(bus, target)
	if err != nil {
		return err
	}

	// Listen before connecting: the sink dials us as soon as the group is up.
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{Port: wfdPort})
	if err != nil {
		return fmt.Errorf("listen %d: %w", wfdPort, err)
	}
	defer ln.Close()

	iface, disconnect, err := connectP2P(bus, peer)
	if err != nil {
		return err
	}
	defer disconnect()

	c, err := sinkConn(ln, iface, peer, 60*time.Second)
	if err != nil {
		return err
	}
	logx.OKf("miracast", "sink connected from %s", c.RemoteAddr())

	q := quirksFor(peer.Name)
	o := wfdOpts{W: d.W, H: d.H, FPS: d.FPS, NoKeepalive: q.noKeepalive}
	in := uibcFor(opts)
	if in != nil {
		uln, err := net.ListenTCP("tcp", &net.TCPAddr{Port: uibcPort})
		if err != nil {
			logx.Warnf("miracast", "no input from the TV: listen %d: %v", uibcPort, err)
		} else {
			defer uln.Close()
			go serveUIBC(uln, c.RemoteAddr().(*net.TCPAddr).IP, in)
			o.UIBC = in.caps()
		}
	}
	src := "" // smon output device's monitor; "" sends video only
	if snd != nil {
		if src, err = snd.Source(); err != nil {
			logx.Warnf("audio", "audio off: %v", err)
		}
	}
	o.Audio = src != ""
	return runWFD(c, o, func(p wfdParams) (func(), <-chan error, error) {
		gop := p.FPS // 1 s GOP: smon ignores keyframe requests
		if q.maxGOP > 0 && gop > q.maxGOP {
			gop = q.maxGOP
		}
		if (p.W != d.W || p.H != d.H) && d.CanResize() { // extend: match the sink 1:1, no scaling
			if err := d.Resize(p.W, p.H); err != nil {
				logx.Warnf("miracast", "monitor stays %dx%d, scaled to %dx%d: %v", d.W, d.H, p.W, p.H, err)
			} else {
				logx.Infof("miracast", "monitor resized to the sink's %dx%d", p.W, p.H)
			}
		}
		if in != nil {
			in.w.Store(int32(p.W))
			in.h.Store(int32(p.H))
		}
		host := c.RemoteAddr().(*net.TCPAddr).IP
		if !opts.AOSP {
			send := fmt.Sprintf("rtpmp2tpay pt=33 mtu=1328 ! udpsink host=%s port=%d bind-port=%d sync=false async=false", host, p.Port, sourcePort(p))
			return startGst(d.Pipeline(kbps, p.W, p.H, p.FPS, gop, wfdTail(p, src, 0x1000, send)))
		}
		return playAOSP(d, kbps, gop, p, src, &net.UDPAddr{IP: host, Port: p.Port})
	})
}

// uibcFor wraps the input devices in opts for UIBC; nil without any.
func uibcFor(opts Options) *uibcInput {
	if opts.Touch == nil && opts.Keyboard == nil {
		return nil
	}
	in := &uibcInput{}
	if opts.Touch != nil { // a nil *Touch in the interface would not be nil
		in.touch = opts.Touch
	}
	if opts.Keyboard != nil {
		in.kbd = opts.Keyboard
	}
	return in
}

// playAOSP streams like the default path, but through relayTS, which
// rewrites the PAT and PMT the way Android-based sinks need.
func playAOSP(d *display.Display, kbps, gop int, p wfdParams, src string, sink *net.UDPAddr) (func(), <-chan error, error) {
	in, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, nil, err
	}
	out, err := net.ListenUDP("udp", &net.UDPAddr{Port: sourcePort(p)})
	if err != nil {
		in.Close()
		return nil, nil, err
	}
	send := fmt.Sprintf("udpsink host=127.0.0.1 port=%d sync=false async=false", in.LocalAddr().(*net.UDPAddr).Port)
	stop, done, err := startGst(d.Pipeline(kbps, p.W, p.H, p.FPS, gop, wfdTail(p, src, aospPMT, send)))
	if err != nil {
		in.Close()
		out.Close()
		return nil, nil, err
	}
	go func() {
		if err := relayTS(in, out, sink); err != nil {
			logx.Warnf("miracast", "relay to the sink: %v", err)
		}
	}()
	logx.Infof("miracast", "-aosp: PMT on 0x%04x, tables version %d", aospPMT, tsVersion)
	return func() { stop(); in.Close(); out.Close() }, done, nil
}

// wfdTail muxes the encoded H.264 (and AAC from the pulse source src, if
// the sink takes audio) into MPEG-TS with the PIDs the WFD spec uses (video
// 0x1011, audio 0x1100; the PMT on pmt, 0x1000 normally), 7 packets per
// buffer, and hands it to send. Some sinks show a black screen with
// mpegtsmux's default PIDs.
func wfdTail(p wfdParams, src string, pmt int, send string) string {
	t := "queue ! mux.sink_4113 " +
		fmt.Sprintf("mpegtsmux name=mux alignment=7 prog-map=program_map,sink_4113=(int)1,sink_4352=(int)1,PMT_1=(uint)%d ", pmt) +
		"pat-interval=9000 pmt-interval=9000 pcr-interval=3600 ! " + send
	if p.Audio {
		t += " pulsesrc device=" + src + " ! audioconvert ! audioresample ! audio/x-raw,rate=48000,channels=2 ! avenc_aac ! aacparse ! queue ! mux.sink_4352"
	}
	return t
}

// quirks are the per-sink workarounds, chosen by the sink's P2P name.
type quirks struct {
	noKeepalive bool // never send M16
	maxGOP      int  // cap the keyframe interval, 0 for none
}

func quirksFor(name string) quirks {
	switch {
	case strings.Contains(strings.ToLower(name), "microsoft"): // the adapter answers M16 with TEARDOWN
		return quirks{noKeepalive: true}
	case strings.Contains(strings.ToUpper(name), "LG"): // LG sinks need a GOP of at most 30 frames
		return quirks{maxGOP: 30}
	}
	return quirks{}
}

// sinkConn waits for the sink's RTSP connection on ln, accepting only peers
// on the P2P group interface. Sinks that wait for the source to connect
// (Samsung 2024+, some LG) are dialled once 4 s pass without one.
func sinkConn(ln *net.TCPListener, iface string, peer p2pPeer, timeout time.Duration) (net.Conn, error) {
	conns := make(chan net.Conn, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return // ln closed
			}
			if !onIface(iface, c.RemoteAddr()) {
				logx.Warnf("miracast", "ignoring a connection from %s: not on %s", c.RemoteAddr(), iface)
				c.Close()
				continue
			}
			select {
			case conns <- c:
			default:
				c.Close()
			}
			return
		}
	}()
	deadline := time.After(timeout)
	probe := time.NewTicker(3 * time.Second)
	defer probe.Stop()
	start := time.Now()
	for {
		select {
		case c := <-conns:
			return c, nil
		case <-probe.C:
			if time.Since(start) < 4*time.Second || peer.Port == 0 {
				continue
			}
			for _, ip := range neighbours(iface) {
				if c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, fmt.Sprint(peer.Port)), 2*time.Second); err == nil {
					logx.Infof("miracast", "the sink waits to be called; connected to it at %s", c.RemoteAddr())
					return c, nil
				}
			}
		case <-deadline:
			return nil, fmt.Errorf("sink never connected to port %d (firewall? `sudo ufw allow %d/tcp`; `smon doctor` checks the setup)", wfdPort, wfdPort)
		}
	}
}

// onIface reports whether addr is in a subnet of the network interface.
func onIface(iface string, addr net.Addr) bool {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	addrs, _ := ifc.Addrs()
	ip := addr.(*net.TCPAddr).IP
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.Contains(ip) {
			return true
		}
	}
	return false
}

// neighbours lists the IPv4 addresses the kernel has seen on iface.
func neighbours(iface string) []string {
	out, err := exec.Command("ip", "-4", "-j", "neigh", "show", "dev", iface).Output()
	if err != nil {
		return nil
	}
	var l []struct {
		Dst string `json:"dst"`
	}
	_ = json.Unmarshal(out, &l)
	var ips []string
	for _, n := range l {
		ips = append(ips, n.Dst)
	}
	return ips
}

// wfdPort is the WFD RTSP control port the sink connects to.
const wfdPort = 7236

// findPeer scans for the sink whose name or MAC is target, up to three times.
func findPeer(bus *dbus.Conn, target string) (p2pPeer, error) {
	for range 3 {
		peers, err := findMiracast(bus, 6*time.Second)
		if err != nil {
			return p2pPeer{}, err
		}
		for _, p := range peers {
			if strings.EqualFold(p.Name, target) || strings.EqualFold(p.MAC, target) {
				return p, nil
			}
		}
	}
	return p2pPeer{}, fmt.Errorf("miracast sink %q not found", target)
}

// connectP2P asks NetworkManager for a Wi-Fi Direct link to peer, waits
// for it, and returns the P2P group interface and a func that tears it down.
func connectP2P(bus *dbus.Conn, peer p2pPeer) (iface string, disconnect func(), err error) {
	dev, err := p2pDevice(bus)
	if err != nil {
		return "", nil, err
	}
	u, err := user.Current()
	if err != nil {
		return "", nil, err
	}
	conn := map[string]dbus.Variant{
		"id":          dbus.MakeVariant("smon " + peer.Name),
		"type":        dbus.MakeVariant("wifi-p2p"),
		"autoconnect": dbus.MakeVariant(false),
		"permissions": dbus.MakeVariant([]string{"user:" + u.Username + ":"}),
	}
	var fw bool
	if bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.fedoraproject.FirewallD1").Store(&fw) == nil && fw {
		// The link only reaches the TV; firewalld lets its RTSP connection in
		// only in a trusted zone. The connection is volatile, so this goes with it.
		conn["zone"] = dbus.MakeVariant("trusted")
	}
	settings := map[string]map[string]dbus.Variant{
		"connection": conn,
		"wifi-p2p": {
			"peer": dbus.MakeVariant(peer.MAC),
			// Source device info, RTSP control port 7236, 200 Mbps max throughput.
			"wfd-ies": dbus.MakeVariant([]byte{0x00, 0x00, 0x06, 0x00, 0x90, 0x1c, 0x44, 0x00, 0xc8}),
		},
		"ipv4": {"method": dbus.MakeVariant("auto"), "never-default": dbus.MakeVariant(true)},
		"ipv6": {"method": dbus.MakeVariant("auto"), "never-default": dbus.MakeVariant(true), "may-fail": dbus.MakeVariant(true)},
	}
	opts := map[string]dbus.Variant{
		"bind-activation": dbus.MakeVariant("dbus-client"), // NM drops the link if we die
		"persist":         dbus.MakeVariant("volatile"),
	}
	var path, active dbus.ObjectPath
	var result map[string]dbus.Variant
	logx.Hintf("miracast", "connecting to %s (%s): accept the request on the TV", peer.Name, peer.MAC)
	nm := bus.Object(nmDest, nmPath)
	if err := nm.Call(nmDest+".AddAndActivateConnection2", 0, settings, dev.Path(), peer.Path, opts).Store(&path, &active, &result); err != nil {
		return "", nil, fmt.Errorf("AddAndActivateConnection2: %w", err)
	}
	disconnect = func() { nm.Call(nmDest+".DeactivateConnection", 0, active) }
	if iface, err = waitActive(bus, active, 35*time.Second); err != nil {
		disconnect()
		return "", nil, err
	}
	logx.OKf("miracast", "Wi-Fi Direct link up on %s", iface)
	return iface, disconnect, nil
}

// waitActive waits for an active NetworkManager connection to come up and
// returns its IP interface (the P2P group interface).
func waitActive(bus *dbus.Conn, active dbus.ObjectPath, timeout time.Duration) (string, error) {
	const ac = nmDest + ".Connection.Active"
	o := bus.Object(nmDest, active)
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		st, err := o.GetProperty(ac + ".State")
		if err != nil { // the object goes away when activation fails
			return "", fmt.Errorf("Wi-Fi Direct link failed (declined on the TV?): %w", err)
		}
		switch st.Value().(uint32) {
		case 2: // NM_ACTIVE_CONNECTION_STATE_ACTIVATED
			devs, _ := o.GetProperty(ac + ".Devices")
			for _, d := range devs.Value().([]dbus.ObjectPath) {
				ifc, _ := bus.Object(nmDest, d).GetProperty(nmDest + ".Device.IpInterface")
				if s, _ := ifc.Value().(string); s != "" && !strings.HasPrefix(s, "p2p-dev-") {
					return s, nil
				}
			}
		case 3, 4: // deactivating, deactivated
			return "", errors.New("Wi-Fi Direct link failed (declined on the TV, or no P2P group slot free: `smon doctor`)")
		}
	}
	return "", errors.New("Wi-Fi Direct link not up after 35 s (accept the request on the TV)")
}

// startGst reports when a started pipeline exits.
func startGst(g *gst.Pipeline, err error) (func(), <-chan error, error) {
	if err != nil {
		return nil, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- g.Wait() }()
	return g.Stop, done, nil
}

// P2PReady reports whether NetworkManager has a Wi-Fi P2P device, which
// Miracast needs (`smon doctor`).
func P2PReady() error {
	bus, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	_, err = p2pDevice(bus)
	return err
}
