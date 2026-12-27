// packet_parser: generate 4096 big-endian packets, then run 10,000,000 header
// parses + folded ones'-complement 16-bit payload checksums.
package main

import (
	"encoding/binary"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps    = uint64(10000000)
	numPkts = 4096
	hdrSize = 32
)

type header struct {
	magic, src, dst, seq, ts                         uint32
	hdrLen, srcPort, dstPort, payloadLen, headerCsum uint16
	version, flags                                   uint8
}

func sum16(p []byte) uint16 {
	var s uint32
	i := 0
	for i+1 < len(p) {
		s += uint32(binary.BigEndian.Uint16(p[i : i+2]))
		i += 2
	}
	if i < len(p) {
		s += uint32(p[i]) << 8
	}
	for s>>16 != 0 {
		s = (s & 0xFFFF) + (s >> 16)
	}
	return uint16(s)
}

func parse(pkt []byte) (header, bool) {
	if len(pkt) < hdrSize {
		return header{}, false
	}
	h := header{
		magic:      binary.BigEndian.Uint32(pkt[0:4]),
		version:    pkt[4],
		flags:      pkt[5],
		hdrLen:     binary.BigEndian.Uint16(pkt[6:8]),
		src:        binary.BigEndian.Uint32(pkt[8:12]),
		dst:        binary.BigEndian.Uint32(pkt[12:16]),
		srcPort:    binary.BigEndian.Uint16(pkt[16:18]),
		dstPort:    binary.BigEndian.Uint16(pkt[18:20]),
		seq:        binary.BigEndian.Uint32(pkt[20:24]),
		payloadLen: binary.BigEndian.Uint16(pkt[24:26]),
		headerCsum: binary.BigEndian.Uint16(pkt[26:28]),
		ts:         binary.BigEndian.Uint32(pkt[28:32]),
	}
	if h.magic != 0xCAFEF00D || h.hdrLen != hdrSize {
		return header{}, false
	}
	if sum16(pkt[:hdrSize]) != 0xFFFF {
		return header{}, false
	}
	if hdrSize+int(h.payloadLen) > len(pkt) {
		return header{}, false
	}
	return h, true
}

func genPacket(buf []byte, off int, lcg *benchutil.LCG) int {
	x1, x2, x3 := lcg.Next(), lcg.Next(), lcg.Next()
	p := buf[off:]
	plen := uint16(16 + (x3 >> 57))
	seq := uint32(x2)
	binary.BigEndian.PutUint32(p[0:4], 0xCAFEF00D)
	p[4] = 1
	p[5] = uint8(x3 >> 32)
	binary.BigEndian.PutUint16(p[6:8], hdrSize)
	binary.BigEndian.PutUint32(p[8:12], uint32(x1>>32))
	binary.BigEndian.PutUint32(p[12:16], uint32(x1))
	binary.BigEndian.PutUint16(p[16:18], uint16(x2>>48))
	binary.BigEndian.PutUint16(p[18:20], uint16(x2>>32))
	binary.BigEndian.PutUint32(p[20:24], seq)
	binary.BigEndian.PutUint16(p[24:26], plen)
	binary.BigEndian.PutUint16(p[26:28], 0)
	binary.BigEndian.PutUint32(p[28:32], uint32(x3))
	binary.BigEndian.PutUint16(p[26:28], ^sum16(p[:hdrSize]))
	for j := uint32(0); j < uint32(plen); j++ {
		p[hdrSize+int(j)] = uint8(seq + j)
	}
	return off + hdrSize + int(plen)
}

func main() {
	var offsets [numPkts]int
	buf := make([]byte, numPkts*(hdrSize+144))
	lcg := benchutil.NewLCG(benchutil.LCGSeed)
	totalLen := 0
	for i := 0; i < numPkts; i++ {
		offsets[i] = totalLen
		totalLen = genPacket(buf, totalLen, &lcg)
	}
	buf = buf[:totalLen]
	s := benchutil.NewSampler(nOps)
	var checksum uint64

	start := benchutil.NowNS()
	for i := uint64(0); i < nOps; i++ {
		off := offsets[i&(numPkts-1)]
		w := s.Want(i)
		if w {
			s.Begin()
		}
		h, ok := parse(buf[off:])
		if !ok {
			benchutil.Abort()
		}
		psum := sum16(buf[off+hdrSize : off+hdrSize+int(h.payloadLen)])
		if w {
			s.End()
		}
		checksum += uint64(h.seq) ^ (uint64(psum) << 32)
	}
	ns := benchutil.NowNS() - start

	s.Report(nOps, ns, checksum)
}
