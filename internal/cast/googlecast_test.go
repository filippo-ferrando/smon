package cast

import (
	"bytes"
	"testing"
)

func TestCastMsgEncoding(t *testing.T) {
	m := castMsg{Source: "sender-0", Dest: "receiver-0", Namespace: nsConnection, Payload: `{"type":"CONNECT"}`}
	b := m.encode()
	// protocol_version=0, then source_id (field 2, length 8): the bytes every
	// Cast sender's first message starts with.
	if want := append([]byte{0x08, 0x00, 0x12, 0x08}, "sender-0"...); !bytes.HasPrefix(b, want) {
		t.Fatalf("encode prefix = % x", b[:12])
	}
	if !bytes.Contains(b, []byte{0x28, 0x00, 0x32, 18}) { // payload_type=0, payload_utf8 length 18
		t.Errorf("encode: payload fields missing: % x", b)
	}
	got, err := decodeCastMsg(b)
	if err != nil || got != m {
		t.Fatalf("decode = %+v, %v", got, err)
	}
	if _, err := decodeCastMsg([]byte{0x12, 0x40, 'x'}); err == nil {
		t.Error("truncated string: want an error")
	}
}

func TestMediaEnded(t *testing.T) {
	for payload, want := range map[string]bool{
		`{"type":"MEDIA_STATUS","status":[{"playerState":"PLAYING"}]}`:                         false,
		`{"type":"MEDIA_STATUS","status":[{"playerState":"IDLE","idleReason":"INTERRUPTED"}]}`: false,
		`{"type":"MEDIA_STATUS","status":[{"playerState":"IDLE","idleReason":"ERROR"}]}`:       true,
		`{"type":"LOAD_FAILED","requestId":2}`:                                                 true,
	} {
		if got, _ := mediaEnded(payload); got != want {
			t.Errorf("mediaEnded(%s) = %v", payload, got)
		}
	}
}

func TestTxtValue(t *testing.T) {
	txt := `"rs=" "nf=1" "fn=Living Room TV" "md=Chromecast"`
	if got := txtValue(txt, "fn"); got != "Living Room TV" {
		t.Errorf("fn = %q", got)
	}
	if got := txtValue(txt, "xx"); got != "" {
		t.Errorf("xx = %q", got)
	}
}
