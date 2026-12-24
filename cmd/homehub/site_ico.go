package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
)

// The caller limits file size. Validate every directory entry before serving
// the original multi-resolution icon. Zero in a dimension represents 256.
func validSiteICO(data []byte) bool {
	if len(data) < 6 || !bytes.Equal(data[:4], []byte{0, 0, 1, 0}) {
		return false
	}
	u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	n := int(u16(data[4:]))
	if n == 0 || n > 64 || len(data) < 6+16*n {
		return false
	}
	for i := 0; i < n; i++ {
		e := data[6+i*16:]
		start, size := int(u32(e[12:])), int(u32(e[8:]))
		if start < 6+n*16 || start > len(data) || size < 8 || size > len(data)-start || e[3] != 0 {
			return false
		}
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		frame := data[start : start+size]
		if bytes.HasPrefix(frame, []byte("\x89PNG\r\n\x1a\n")) {
			cfg, err := png.DecodeConfig(bytes.NewReader(frame))
			if err != nil || cfg.Width != w || cfg.Height != h {
				return false
			}
			if _, err = png.Decode(bytes.NewReader(frame)); err != nil {
				return false
			}
			continue
		}
		// Windows DIBs store XOR pixels followed by the 1-bit AND mask.
		if len(frame) < 40 || u32(frame[4:]) != uint32(w) || u32(frame[8:]) != uint32(2*h) || u16(frame[12:]) != 1 {
			return false
		}
		header := int(u32(frame))
		switch header {
		case 40, 52, 56, 108, 124:
		default:
			return false
		}
		bits := int(u16(frame[14:]))
		switch bits {
		case 1, 4, 8, 16, 24, 32:
		default:
			return false
		}
		switch u32(frame[16:]) {
		case 0:
		case 3:
			if bits != 16 && bits != 32 {
				return false
			}
			if header == 40 {
				header += 12
			}
		default:
			return false
		}
		colors := u32(frame[32:])
		if colors > 256 {
			return false
		}
		if colors == 0 && bits <= 8 {
			colors = 1 << bits
		}
		need := header + 4*int(colors) + ((w*bits+31)/32)*4*h
		if bits != 32 {
			need += ((w + 31) / 32) * 4 * h
		}
		if len(frame) < need {
			return false
		}
	}
	return true
}
