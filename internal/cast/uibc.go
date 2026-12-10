package cast

// UIBC, the Wi-Fi Display user input back channel: the sink (a TV with a
// touchscreen, remote pointer or keyboard) sends generic input events back
// over TCP, and smon plays them on its virtual touchscreen and keyboard,
// the same devices -input and -keyboard give browser viewers.

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync/atomic"

	"smon/internal/logx"
)

// uibcPort is the TCP port the sink connects to for UIBC.
const uibcPort = 7239

// uibcOwner namespaces the sink's pointers and keys in the input devices,
// apart from any browser viewer's.
const uibcOwner = 0x7ffe

// Generic input type ids (WFD spec, table 5-15).
const (
	uibcDown    = 0 // left mouse down / touch down
	uibcUp      = 1
	uibcMove    = 2
	uibcKeyDown = 3
	uibcKeyUp   = 4
)

// pointer and keys are what *touch.Touch and *touch.Keyboard do for UIBC.
type (
	pointer interface {
		Event(owner int, kind byte, id int, x, y float64)
		Release(owner int)
	}
	keys interface {
		Key(owner int, code string, down bool)
		Text(s string)
		Release(owner int)
	}
)

// uibcInput plays a sink's input on smon's devices (nil: none). w and h are
// the negotiated video size, which the sink's coordinates are in.
type uibcInput struct {
	touch pointer
	kbd   keys
	w, h  atomic.Int32
}

// caps is the generic_cap_list smon can offer with these devices.
func (u *uibcInput) caps() []string {
	var c []string
	if u.kbd != nil {
		c = append(c, "Keyboard")
	}
	if u.touch != nil {
		c = append(c, "Mouse", "SingleTouch", "MultiTouch")
	}
	return c
}

// uibcCaps picks the generic input types both sides have from the sink's
// wfd_uibc_capability ("input_category_list=GENERIC;generic_cap_list=Mouse,
// SingleTouch;hidc_cap_list=none;port=none"); nil if none.
func uibcCaps(sink string, ours []string) []string {
	var theirs []string
	for kv := range strings.SplitSeq(sink, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(kv), "generic_cap_list="); ok {
			for c := range strings.SplitSeq(v, ",") {
				theirs = append(theirs, strings.ToLower(strings.TrimSpace(c)))
			}
		}
	}
	var both []string
	for _, c := range ours {
		if slices.Contains(theirs, strings.ToLower(c)) {
			both = append(both, c)
		}
	}
	return both
}

// serveUIBC accepts the sink's UIBC connections on ln (only from sinkIP)
// and plays their input, until ln is closed.
func serveUIBC(ln *net.TCPListener, sinkIP net.IP, u *uibcInput) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		if !c.RemoteAddr().(*net.TCPAddr).IP.Equal(sinkIP) {
			c.Close()
			continue
		}
		logx.OKf("miracast", "the TV's input is connected (UIBC)")
		err = readUIBC(c, u.event)
		c.Close()
		u.release()
		if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
			logx.Warnf("miracast", "UIBC: %v", err)
		}
	}
}

// readUIBC reads UIBC packets from r and calls event with each generic
// input (type id and body), until r fails. A packet whose header makes no
// sense is skipped one byte at a time, to find the next one.
//
// Header: version (3 bits, 0), timestamp flag T, reserved, input category
// (4 bits, 0 generic), length (16 bits, header included), then 2 bytes of
// timestamp when T is set. A generic body is type (8 bits), length (16 bits),
// then that many bytes.
func readUIBC(r io.Reader, event func(typ byte, body []byte)) error {
	br := bufio.NewReader(r)
	for {
		h, err := br.Peek(4)
		if err != nil {
			return err
		}
		n := int(binary.BigEndian.Uint16(h[2:]))
		if h[0]>>5 != 0 || n < 4 || n > 4096 {
			_, _ = br.Discard(1)
			continue
		}
		pkt := make([]byte, n)
		if _, err := io.ReadFull(br, pkt); err != nil {
			return err
		}
		if pkt[1]&0x0f != 0 { // HIDC: not offered
			continue
		}
		body := pkt[4:]
		if pkt[0]&0x10 != 0 && len(body) >= 2 { // timestamp
			body = body[2:]
		}
		for len(body) >= 3 {
			typ, l := body[0], int(binary.BigEndian.Uint16(body[1:]))
			if 3+l > len(body) {
				break
			}
			event(typ, body[3:3+l])
			body = body[3+l:]
		}
	}
}

// uibcKeys are the key codes that are not printable ASCII.
var uibcKeys = map[uint16]string{0x08: "Backspace", 0x09: "Tab", 0x0a: "Enter", 0x0d: "Enter", 0x1b: "Escape", 0x7f: "Delete"}

// event plays one generic input.
func (u *uibcInput) event(typ byte, b []byte) {
	switch typ {
	case uibcDown, uibcUp, uibcMove:
		w, h := float64(u.w.Load()), float64(u.h.Load())
		if u.touch == nil || w == 0 || len(b) < 1 {
			return
		}
		kind := map[byte]byte{uibcDown: 'd', uibcUp: 'u', uibcMove: 'm'}[typ]
		for p := b[1:]; len(p) >= 5 && b[0] > 0; p = p[5:] { // count, then id, x, y per pointer
			x, y := float64(binary.BigEndian.Uint16(p[1:])), float64(binary.BigEndian.Uint16(p[3:]))
			u.touch.Event(uibcOwner, kind, int(p[0]), x/w, y/h)
		}
	case uibcKeyDown, uibcKeyUp:
		if u.kbd == nil || len(b) < 3 {
			return
		}
		code := binary.BigEndian.Uint16(b[1:]) // after a reserved byte
		down := typ == uibcKeyDown
		switch name, ok := uibcKeys[code]; {
		case ok:
			u.kbd.Key(uibcOwner, name, down)
		case down && code >= 0x20 && code < 0x7f: // printable: typed with shift if it needs it
			u.kbd.Text(string(rune(code)))
		}
	}
	// zoom, scroll and rotate (5 to 8) have no device to play on
}

// release lifts whatever the sink left pressed.
func (u *uibcInput) release() {
	if u.touch != nil {
		u.touch.Release(uibcOwner)
	}
	if u.kbd != nil {
		u.kbd.Release(uibcOwner)
	}
}
