package cast

// Google Cast (Chromecast, Google TV, Cast-enabled TVs): launch the Default
// Media Receiver and LOAD our HLS stream. The Cast v2 protocol is protobuf
// CastMessages over TLS on 8009, each behind a 4-byte length; the message
// has six simple fields, so it is encoded here by hand.

import (
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/logx"
)

const (
	nsConnection = "urn:x-cast:com.google.cast.tp.connection"
	nsHeartbeat  = "urn:x-cast:com.google.cast.tp.heartbeat"
	nsReceiver   = "urn:x-cast:com.google.cast.receiver"
	nsMedia      = "urn:x-cast:com.google.cast.media"

	defaultMediaReceiver = "CC1AD845"
)

// castMsg is a CastMessage with a UTF-8 (JSON) payload.
type castMsg struct {
	Source, Dest, Namespace, Payload string
}

// encode serializes m as protobuf: protocol_version (1) and payload_type (5)
// stay 0, which proto3-style encoders may omit, but receivers expect them.
func (m castMsg) encode() []byte {
	b := binary.AppendUvarint(nil, 1<<3|0)
	b = append(b, 0) // protocol_version CASTV2_1_0
	for _, f := range []struct {
		n int
		s string
	}{{2, m.Source}, {3, m.Dest}, {4, m.Namespace}} {
		b = appendString(b, f.n, f.s)
	}
	b = binary.AppendUvarint(b, 5<<3|0)
	b = append(b, 0) // payload_type STRING
	return appendString(b, 6, m.Payload)
}

func appendString(b []byte, field int, s string) []byte {
	b = binary.AppendUvarint(b, uint64(field)<<3|2)
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

// decodeCastMsg parses a CastMessage, ignoring fields smon doesn't use.
func decodeCastMsg(b []byte) (castMsg, error) {
	var m castMsg
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return m, errors.New("cast: bad tag")
		}
		b = b[n:]
		switch tag & 7 {
		case 0: // varint
			_, n = binary.Uvarint(b)
			if n <= 0 {
				return m, errors.New("cast: bad varint")
			}
			b = b[n:]
		case 2: // length-delimited
			l, n := binary.Uvarint(b)
			if n <= 0 || uint64(len(b)-n) < l {
				return m, errors.New("cast: bad length")
			}
			s := string(b[n : n+int(l)])
			b = b[n+int(l):]
			switch tag >> 3 {
			case 2:
				m.Source = s
			case 3:
				m.Dest = s
			case 4:
				m.Namespace = s
			case 6:
				m.Payload = s
			}
		default:
			return m, fmt.Errorf("cast: wire type %d", tag&7)
		}
	}
	return m, nil
}

// castConn is a Cast v2 connection; send is safe from several goroutines.
type castConn struct {
	c  net.Conn
	mu sync.Mutex
}

func (cc *castConn) send(dest, ns string, payload any) error {
	p, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	b := castMsg{Source: "sender-0", Dest: dest, Namespace: ns, Payload: string(p)}.encode()
	cc.mu.Lock()
	defer cc.mu.Unlock()
	_ = cc.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = cc.c.Write(binary.BigEndian.AppendUint32(nil, uint32(len(b))))
	if err == nil {
		_, err = cc.c.Write(b)
	}
	return err
}

func (cc *castConn) recv() (castMsg, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(cc.c, hdr[:]); err != nil {
		return castMsg{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > 1<<20 {
		return castMsg{}, fmt.Errorf("cast: %d-byte message", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(cc.c, b); err != nil {
		return castMsg{}, err
	}
	return decodeCastMsg(b)
}

// castStatus is the part of a receiver message smon reads.
type castStatus struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
	Status struct {
		Applications []struct {
			AppID       string `json:"appId"`
			SessionID   string `json:"sessionId"`
			TransportID string `json:"transportId"`
		} `json:"applications"`
	} `json:"status"`
}

// mediaEnded reads a media-namespace message: whether playback is over, and why.
func mediaEnded(payload string) (bool, string) {
	var m struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
		Status []struct {
			PlayerState string `json:"playerState"`
			IdleReason  string `json:"idleReason"`
		} `json:"status"`
	}
	if json.Unmarshal([]byte(payload), &m) != nil {
		return false, ""
	}
	switch m.Type {
	case "LOAD_FAILED", "LOAD_CANCELLED", "INVALID_REQUEST":
		return true, m.Type + " " + m.Reason
	case "MEDIA_STATUS":
		for _, s := range m.Status {
			// INTERRUPTED is an older item being replaced, as by our own LOAD.
			if s.PlayerState == "IDLE" && (s.IdleReason == "FINISHED" || s.IdleReason == "ERROR" || s.IdleReason == "CANCELLED") {
				return true, "idle: " + s.IdleReason
			}
		}
	}
	return false, ""
}

// castGoogle plays the display on the Cast device named target (friendly
// name, IP or host:port).
func castGoogle(d *display.Display, target string, kbps int, addr string, snd *audio.Audio) error {
	hostport := target
	if net.ParseIP(target) != nil {
		hostport = net.JoinHostPort(target, "8009")
	} else if _, _, err := net.SplitHostPort(target); err != nil {
		rs, err := castReceivers()
		if err != nil {
			return err
		}
		var ok bool
		if hostport, ok = rs[target]; !ok {
			return fmt.Errorf("cast device %q not found, see 'smon list'", target)
		}
	}
	host, _, _ := net.SplitHostPort(hostport)

	// ponytail: device cert not verified (needs Google's device auth); fine on a trusted LAN.
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", hostport, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return fmt.Errorf("cast: %s: %w", hostport, err)
	}
	defer c.Close()
	cc := &castConn{c: c}

	hls, err := startHLS(d, kbps, addr, host, snd)
	if err != nil {
		return err
	}
	defer hls.Close()

	if err := cc.send("receiver-0", nsConnection, map[string]any{"type": "CONNECT"}); err != nil {
		return err
	}
	if err := cc.send("receiver-0", nsReceiver, map[string]any{"type": "LAUNCH", "appId": defaultMediaReceiver, "requestId": 1}); err != nil {
		return err
	}
	go func() { // keep the connection alive; the device drops silent senders
		for range time.Tick(5 * time.Second) {
			if cc.send("receiver-0", nsHeartbeat, map[string]any{"type": "PING"}) != nil {
				return
			}
		}
	}()

	ended := make(chan error, 1)
	go func() { ended <- castSession(cc, d, hls.URL) }()
	select {
	case err := <-ended:
		return err
	case err := <-waitErr(hls):
		return err
	}
}

// waitErr reports when the encode stops.
func waitErr(h *hlsStream) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- h.Wait() }()
	return ch
}

// castSession follows the device: waits for the app, loads the stream, and
// returns when playback ends or the device hangs up.
func castSession(cc *castConn, d *display.Display, url string) error {
	_ = cc.c.SetReadDeadline(time.Now().Add(30 * time.Second)) // the app takes a while to launch
	transport := ""
	for {
		m, err := cc.recv()
		if err != nil {
			return fmt.Errorf("cast: %w", err)
		}
		switch m.Namespace {
		case nsHeartbeat:
			var p struct{ Type string }
			if json.Unmarshal([]byte(m.Payload), &p) == nil && p.Type == "PING" {
				_ = cc.send(m.Source, nsHeartbeat, map[string]any{"type": "PONG"})
			}
		case nsConnection:
			if transport != "" && m.Source == transport {
				return errors.New("cast: the receiver closed the session")
			}
		case nsReceiver:
			if transport != "" {
				continue
			}
			var s castStatus
			if json.Unmarshal([]byte(m.Payload), &s) != nil {
				continue
			}
			if s.Type == "LAUNCH_ERROR" {
				return fmt.Errorf("cast: launch failed: %s", s.Reason)
			}
			for _, a := range s.Status.Applications {
				if a.AppID != defaultMediaReceiver || a.TransportID == "" {
					continue
				}
				transport = a.TransportID
				session := a.SessionID
				d.AtClose(func() {
					_ = cc.send("receiver-0", nsReceiver, map[string]any{"type": "STOP", "sessionId": session, "requestId": 3})
				})
				if err := cc.send(transport, nsConnection, map[string]any{"type": "CONNECT"}); err != nil {
					return err
				}
				load := map[string]any{"type": "LOAD", "requestId": 2, "autoplay": true,
					"media": map[string]any{"contentId": url, "contentType": "application/x-mpegURL", "streamType": "LIVE"}}
				if err := cc.send(transport, nsMedia, load); err != nil {
					return err
				}
				logx.OKf("cast", "playing %s; expect a few seconds of delay", url)
				_ = cc.c.SetReadDeadline(time.Time{})
			}
		case nsMedia:
			if done, why := mediaEnded(m.Payload); done {
				return fmt.Errorf("cast: playback stopped (%s)", why)
			}
		}
	}
}
