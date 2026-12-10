package cast

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
)

// fakeInput records what UIBC plays.
type fakeInput struct{ got []string }

func (f *fakeInput) Event(owner int, kind byte, id int, x, y float64) {
	f.got = append(f.got, fmt.Sprintf("%c %d %.2f %.2f", kind, id, x, y))
}

func (f *fakeInput) Key(owner int, code string, down bool) {
	f.got = append(f.got, fmt.Sprintf("key %s %v", code, down))
}
func (f *fakeInput) Text(s string)     { f.got = append(f.got, "text "+s) }
func (f *fakeInput) Release(owner int) { f.got = append(f.got, "release") }

// uibcPacket builds a generic UIBC packet holding one input of type typ.
func uibcPacket(ts bool, typ byte, body ...byte) []byte {
	ie := append([]byte{typ, byte(len(body) >> 8), byte(len(body))}, body...)
	hdr := []byte{0x00, 0x00}
	if ts {
		hdr[0] = 0x10
		ie = append([]byte{0x12, 0x34}, ie...)
	}
	n := 4 + len(ie)
	return append(append(hdr, byte(n>>8), byte(n)), ie...)
}

func TestUIBC(t *testing.T) {
	f := &fakeInput{}
	u := &uibcInput{touch: f, kbd: f}
	u.w.Store(1920)
	u.h.Store(1080)
	var stream []byte
	stream = append(stream, uibcPacket(false, uibcDown, 1, 0, 0x03, 0xc0, 0x02, 0x1c)...) // 960, 540
	stream = append(stream, 0xff, 0xee)                                                   // garbage to skip
	stream = append(stream, uibcPacket(true, uibcMove, 2, 0, 0, 0, 0, 0, 1, 0x07, 0x80, 0x04, 0x38)...)
	stream = append(stream, uibcPacket(false, uibcUp, 1, 0, 0x03, 0xc0, 0x02, 0x1c)...)
	stream = append(stream, uibcPacket(false, uibcKeyDown, 0, 0x00, 'A', 0, 0)...)
	stream = append(stream, uibcPacket(false, uibcKeyUp, 0, 0x00, 'A', 0, 0)...)
	stream = append(stream, uibcPacket(false, uibcKeyDown, 0, 0x00, 0x08, 0, 0)...)
	stream = append(stream, uibcPacket(false, uibcKeyUp, 0, 0x00, 0x08, 0, 0)...)
	stream = append(stream, uibcPacket(false, 6, 0, 1)...) // vertical scroll: ignored
	if err := readUIBC(bytes.NewReader(stream), u.event); err == nil {
		t.Fatal("no EOF")
	}
	want := []string{
		"d 0 0.50 0.50",
		"m 0 0.00 0.00", "m 1 1.00 1.00",
		"u 0 0.50 0.50",
		"text A",
		"key Backspace true", "key Backspace false",
	}
	if !slices.Equal(f.got, want) {
		t.Errorf("got  %q\nwant %q", f.got, want)
	}
}

func TestUIBCCaps(t *testing.T) {
	ours := []string{"Keyboard", "Mouse", "SingleTouch", "MultiTouch"}
	if got := uibcCaps("input_category_list=GENERIC, HIDC;generic_cap_list=Keyboard, SingleTouch;hidc_cap_list=Mouse/USB;port=none", ours); !slices.Equal(got, []string{"Keyboard", "SingleTouch"}) {
		t.Errorf("got %q", got)
	}
	if got := uibcCaps("input_category_list=HIDC;generic_cap_list=none;hidc_cap_list=Keyboard/USB;port=none", ours); got != nil {
		t.Errorf("HIDC only: %q", got)
	}
}
