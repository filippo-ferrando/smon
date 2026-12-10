package cast

// Roku: it has no browser, but its built-in "Play on Roku" player (channel
// 15985) takes an HLS URL through the ECP API on port 8060.

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/logx"
)

// rokuPost sends one ECP command to the Roku at ip.
func rokuPost(ip, path string) error {
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Post("http://"+ip+":8060"+path, "", nil)
	if err != nil {
		return fmt.Errorf("roku: %w (Settings → System → Advanced system settings → Control by mobile apps → Network access: Default or Permissive)", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("roku %s: %s", path, resp.Status)
	}
	return nil
}

// castRoku plays the display on the Roku at ip.
func castRoku(d *display.Display, ip string, kbps int, addr string, snd *audio.Audio) error {
	hls, err := startHLS(d, kbps, addr, ip, snd)
	if err != nil {
		return err
	}
	defer hls.Close()
	q := url.Values{"t": {"v"}, "u": {hls.URL}, "k": {"(null)"}, "videoName": {"smon"}, "videoFormat": {"hls"}}
	if err := rokuPost(ip, "/input/15985?"+q.Encode()); err != nil {
		return err
	}
	d.AtClose(func() { _ = rokuPost(ip, "/keypress/Home") })
	logx.OKf("roku", "playing %s; expect a few seconds of delay", hls.URL)
	return hls.Wait()
}
