// wal: append 2,000,000 64-byte records with 16-byte LE headers and IEEE CRC-32
// to an in-memory log, then replay and verify every CRC.
package main

import (
	"encoding/binary"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps    = uint64(2000000)
	payload = 64
	hdrSize = 16
)

var crcTable = func() [256]uint32 {
	var t [256]uint32
	for i := uint32(0); i < 256; i++ {
		c := i
		for k := 0; k < 8; k++ {
			if c&1 != 0 {
				c = 0xEDB88320 ^ (c >> 1)
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return t
}()

func crc32IEEE(p []byte) uint32 {
	c := uint32(0xFFFFFFFF)
	for _, b := range p {
		c = crcTable[(c^uint32(b))&0xFF] ^ (c >> 8)
	}
	return c ^ 0xFFFFFFFF
}

type wal struct {
	buf     []byte
	nextLSN uint64
}

func (w *wal) appendRecord(p []byte) uint64 {
	var hdr [hdrSize]byte
	lsn := w.nextLSN
	binary.LittleEndian.PutUint64(hdr[0:8], lsn)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(p)))
	binary.LittleEndian.PutUint32(hdr[12:16], crc32IEEE(p))
	w.buf = append(w.buf, hdr[:]...)
	w.buf = append(w.buf, p...)
	w.nextLSN = lsn + 1
	return lsn
}

func replay(data []byte) (uint64, uint64) {
	var cs, count uint64
	off := 0
	for off+hdrSize <= len(data) {
		lsn := binary.LittleEndian.Uint64(data[off : off+8])
		n := int(binary.LittleEndian.Uint32(data[off+8 : off+12]))
		crc := binary.LittleEndian.Uint32(data[off+12 : off+16])
		end := off + hdrSize + n
		if end > len(data) {
			benchutil.Abort()
		}
		if crc32IEEE(data[off+hdrSize:end]) != crc {
			benchutil.Abort()
		}
		cs = (cs ^ ((lsn << 32) | uint64(crc))) * 0x100000001b3
		count++
		off = end
	}
	return cs, count
}

func main() {
	var w wal
	s := benchutil.NewSampler(nOps)
	var rec [payload]byte

	start := benchutil.NowNS()
	for i := uint64(0); i < nOps; i++ {
		for j := uint64(0); j < payload/8; j++ {
			binary.LittleEndian.PutUint64(rec[8*j:8*j+8], (i+1)*0x9E3779B97F4A7C15+j)
		}
		ws := s.Want(i)
		if ws {
			s.Begin()
		}
		lsn := w.appendRecord(rec[:])
		if ws {
			s.End()
		}
		if lsn != i {
			benchutil.Abort()
		}
	}
	checksum, count := replay(w.buf)
	ns := benchutil.NowNS() - start

	if count != nOps {
		benchutil.Abort()
	}
	s.Report(nOps, ns, checksum)
}
