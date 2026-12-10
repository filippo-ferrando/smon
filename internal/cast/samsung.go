package cast

// Samsung Tizen TVs (2016+): open the TV's browser on our WebRTC page through
// the remote-control websocket on 8002. The TV asks once to allow smon; the
// token it hands back is kept in ~/.config/smon/samsung-<ip>.token.

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"smon/internal/audio"
	"smon/internal/config"
	"smon/internal/display"
	"smon/internal/logx"

	"github.com/gorilla/websocket"
)

// samsungMsg is one event on the Samsung remote-control channel.
type samsungMsg struct {
	Event string `json:"event"`
	Data  struct {
		Token string `json:"token"`
	} `json:"data"`
}

// samsungConnect dials the TV and waits for it to accept us, prompting on
// screen the first time. It saves a new token.
func samsungConnect(ip string) (*websocket.Conn, error) {
	tokenFile := filepath.Join(config.Dir(), "samsung-"+ip+".token")
	token, _ := os.ReadFile(tokenFile)
	q := url.Values{"name": {base64.StdEncoding.EncodeToString([]byte("smon"))}}
	if len(token) > 0 {
		q.Set("token", string(token))
	}
	// ponytail: cert not pinned (self-signed TV cert), same as webOS.
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	ws, _, err := d.Dial("wss://"+ip+":8002/api/v2/channels/samsung.remote.control?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("samsung: %s not reachable on 8002: %w", ip, err)
	}
	if len(token) == 0 {
		logx.Hintf("samsung", "allow smon on the TV")
	}
	_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second)) // time to press Allow
	for {
		_, b, err := ws.ReadMessage()
		if err != nil {
			ws.Close()
			return nil, fmt.Errorf("samsung connect: %w", err)
		}
		tok, ok, err := samsungEvent(b)
		if err != nil {
			ws.Close()
			return nil, err
		}
		if !ok {
			continue
		}
		if tok != "" && tok != string(token) {
			saveKey(tokenFile, tok)
		}
		_ = ws.SetReadDeadline(time.Time{})
		return ws, nil
	}
}

// samsungEvent reads one channel message: connected (with the token, if the
// TV sent one), an error, or neither.
func samsungEvent(b []byte) (token string, connected bool, err error) {
	var m samsungMsg
	if err := json.Unmarshal(b, &m); err != nil {
		return "", false, nil // not ours
	}
	switch m.Event {
	case "ms.channel.connect":
		return m.Data.Token, true, nil
	case "ms.channel.unauthorized":
		return "", false, fmt.Errorf("samsung: the TV refused smon (Settings → General → External Device Manager → Device Connection Manager)")
	case "ms.channel.timeOut":
		return "", false, fmt.Errorf("samsung: nobody allowed smon on the TV in time")
	}
	return "", false, nil
}

// samsungOpen launches the TV's browser on url.
func samsungOpen(ws *websocket.Conn, url string) error {
	return ws.WriteJSON(map[string]any{
		"method": "ms.channel.emit",
		"params": map[string]any{
			"event": "ed.apps.launch",
			"to":    "host",
			"data":  map[string]any{"appId": "org.tizen.browser", "action_type": "NATIVE_LAUNCH", "metaTag": url},
		},
	})
}

// castSamsung serves the WebRTC page and points the TV's browser at it.
func castSamsung(d *display.Display, ip string, kbps int, addr string, snd *audio.Audio) error {
	ws, err := samsungConnect(ip)
	if err != nil {
		return err
	}
	defer ws.Close()
	return castBrowser(d, ip, kbps, addr, snd, "samsung", func(url string) error { return samsungOpen(ws, url) })
}
