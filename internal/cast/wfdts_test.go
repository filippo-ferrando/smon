package cast

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// pat is ffmpeg's PAT (program 1 on PMT 0x1000, version 0) in a TS packet.
func pat() []byte {
	p := bytes.Repeat([]byte{0xff}, tsPacket)
	copy(p, []byte{0x47, 0x40, 0x00, 0x10, 0x00, 0x00, 0xb0, 0x0d, 0x00, 0x01, 0xc1, 0x00, 0x00, 0x00, 0x01, 0xf0, 0x00, 0x2a, 0xb1, 0x04, 0xb2})
	return p
}

func TestCRC32MPEG(t *testing.T) {
	if got := crc32MPEG(pat()[5:17]); got != 0x2ab104b2 {
		t.Fatalf("crc %08x, want 2ab104b2", got)
	}
}

func TestBumpVersion(t *testing.T) {
	p := pat()
	bumpVersion(p)
	if v := p[10] >> 1 & 0x1f; v != tsVersion || p[10]&1 != 1 {
		t.Fatalf("version byte %02x", p[10])
	}
	if crc32MPEG(p[5:21]) != 0 { // a section with its CRC sums to 0
		t.Fatal("bad CRC after the bump")
	}
	// mpegtsmux's form: adaptation-field stuffing before the section.
	stuffed := bytes.Repeat([]byte{0xff}, tsPacket)
	section := pat()[5:21]
	copy(stuffed, []byte{0x47, 0x40, 0x00, 0x30, byte(tsPacket - 5 - 1 - len(section)), 0x00})
	copy(stuffed[tsPacket-len(section)-1:], append([]byte{0x00}, section...)) // pointer field, section
	bumpVersion(stuffed)
	sec := stuffed[tsPacket-len(section):]
	if sec[5]>>1&0x1f != tsVersion || crc32MPEG(sec) != 0 {
		t.Fatalf("stuffed packet: % x", sec)
	}

	video := pat()
	video[1], video[2] = 0x50, 0x11 // PID 0x1011: left alone
	before := bytes.Clone(video)
	bumpVersion(video)
	if !bytes.Equal(video, before) {
		t.Fatal("touched a video packet")
	}
}

func TestRelayTS(t *testing.T) {
	in, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	out, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	sink, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer sink.Close()
	done := make(chan error, 1)
	go func() { done <- relayTS(in, out, sink.LocalAddr().(*net.UDPAddr)) }()

	src, _ := net.DialUDP("udp", nil, in.LocalAddr().(*net.UDPAddr))
	_, _ = src.Write(append(pat(), pat()...))
	_ = sink.SetReadDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, 2048)
	n, err := sink.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	if n != 12+2*tsPacket || b[0] != 0x80 || b[1] != rtpMP2T || b[12] != 0x47 || b[12+10]>>1&0x1f != tsVersion {
		t.Fatalf("rtp packet: n=%d header % x", n, b[:16])
	}
	_ = binary.BigEndian.Uint16(b[2:]) // sequence: any start
	in.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
