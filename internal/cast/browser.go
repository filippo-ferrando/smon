package cast

// TVs and sticks with a browser: smon serves the WebRTC viewer and asks the
// device to open it, view-only.

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/logx"
	"smon/internal/web"
)

// castBrowser serves the viewer and calls open with its URL as the device at
// ip sees it.
func castBrowser(d *display.Display, ip string, kbps int, addr string, snd *audio.Audio, scope string, open func(url string) error) error {
	local, err := localIP(ip)
	if err != nil {
		return err
	}
	return web.Serve(d, addr, kbps, web.Options{Audio: snd, Ready: func(port int, token string) error { // view-only: no touch on a TV
		url := fmt.Sprintf("http://%s:%d/?t=%s", local, port, token)
		logx.Infof(scope, "opening %s on the device", url)
		return open(url)
	}})
}

// localIP is our address as the host at ip sees it.
func localIP(ip string) (string, error) {
	c, err := net.Dial("udp", net.JoinHostPort(ip, "9")) // no packets sent; just picks the route
	if err != nil {
		return "", err
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String(), nil
}

// castADB opens the viewer on an Android device over network adb (Fire TV,
// Android TV): target is ip or ip:port.
func castADB(d *display.Display, target string, kbps int, addr string, snd *audio.Audio) error {
	if _, err := exec.LookPath("adb"); err != nil {
		return errors.New("adb: needs adb (android-tools)")
	}
	if !strings.Contains(target, ":") {
		target += ":5555"
	}
	out, err := exec.Command("adb", "connect", target).CombinedOutput()
	// adb connect exits 0 on failure too; only its output tells.
	if err != nil || !strings.Contains(string(out), "connected to") {
		return fmt.Errorf("adb connect %s: %s (enable Developer options → ADB/network debugging, and accept the prompt on the TV)", target, strings.TrimSpace(string(out)))
	}
	host, _, _ := net.SplitHostPort(target)
	return castBrowser(d, host, kbps, addr, snd, "adb", func(url string) error { return web.ADBOpen(target, url) })
}
