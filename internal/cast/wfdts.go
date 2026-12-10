package cast

// The -aosp Miracast path: Android-based sinks (TV boxes, projectors) seed
// their "last seen" PAT/PMT version at 0, so they skip tables that are
// version 0, which is all mpegtsmux writes, and stay on a black screen.
// mpegtsmux can move the PMT but not change the version, so its TS comes
// here over localhost UDP and goes on to the sink as RTP with PAT and PMT
// rewritten to version 1.

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"time"
)

const (
	tsPacket  = 188
	aospPMT   = 0x0100 // the PMT PID AOSP's WFD sink looks at
	rtpMP2T   = 33     // RTP payload type of MPEG-TS
	tsVersion = 1
)

// relayTS sends each datagram of 188-byte TS packets read from in to dst
// as one RTP packet over out, PAT and PMT bumped to tsVersion, until in is
// closed.
func relayTS(in, out *net.UDPConn, dst *net.UDPAddr) error {
	buf := make([]byte, 12+7*tsPacket*2)
	seq := uint16(rand.Uint32())
	ssrc := rand.Uint32()
	start := time.Now()
	for {
		n, err := in.Read(buf[12:])
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		ts := buf[12 : 12+n]
		for i := 0; i+tsPacket <= len(ts); i += tsPacket {
			bumpVersion(ts[i : i+tsPacket])
		}
		buf[0], buf[1] = 0x80, rtpMP2T // RTP v2, no marker
		binary.BigEndian.PutUint16(buf[2:], seq)
		binary.BigEndian.PutUint32(buf[4:], uint32(time.Since(start).Microseconds()*9/100)) // 90 kHz
		binary.BigEndian.PutUint32(buf[8:], ssrc)
		seq++
		if _, err := out.WriteToUDP(buf[:12+n], dst); err != nil {
			return err
		}
	}
}

// bumpVersion sets version_number to tsVersion in a TS packet that starts a
// PAT or PMT section (on PID 0 or aospPMT), and fixes the section's CRC.
// mpegtsmux's PAT and PMT each fit in one packet.
func bumpVersion(p []byte) {
	if len(p) != tsPacket || p[0] != 0x47 || p[1]&0x40 == 0 { // no sync, or no section start
		return
	}
	pid := uint16(p[1]&0x1f)<<8 | uint16(p[2])
	if pid != 0 && pid != aospPMT {
		return
	}
	off := 4
	if p[3]&0x20 != 0 { // adaptation field first
		off += 1 + int(p[4])
	}
	if off >= tsPacket {
		return
	}
	sec := off + 1 + int(p[off]) // after the pointer field
	if sec+8 > tsPacket {
		return
	}
	end := sec + 3 + int(binary.BigEndian.Uint16(p[sec+1:])&0x0fff) // the section, CRC included
	if end > tsPacket || end-4 < sec+8 {
		return
	}
	p[sec+5] = p[sec+5]&0xc1 | tsVersion<<1
	binary.BigEndian.PutUint32(p[end-4:], crc32MPEG(p[sec:end-4]))
}

// crc32MPEG is the CRC-32/MPEG-2 of PSI sections: polynomial 0x04C11DB7,
// MSB first, initial 0xFFFFFFFF, no final XOR.
func crc32MPEG(b []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, c := range b {
		crc ^= uint32(c) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
