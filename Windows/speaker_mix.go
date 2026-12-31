package main

import (
	"encoding/binary"
	"math"
)

// Preserve fractional phase between WASAPI packets, including 44.1 kHz endpoints.
type outputMix struct {
	rate                    uint32
	stride, channels, bytes int
	phase, count            uint32
	sum                     float64
	pcm                     []byte
}

func newOutputMix(header []byte) (outputMix, bool) {
	var m outputMix
	if len(header) < 18 {
		return m, false
	}
	u := binary.LittleEndian.Uint16
	kind := u(header)
	if kind == 0xfffe && len(header) >= 40 {
		kind = u(header[24:])
	}
	m.channels = int(u(header[2:]))
	m.rate = binary.LittleEndian.Uint32(header[4:])
	m.stride = int(u(header[12:]))
	bits := u(header[14:])
	m.bytes = int(bits / 8)
	return m, ((kind == 3 && bits == 32) || (kind == 1 && bits == 16)) && m.channels > 0 && m.channels <= 32 && m.stride == m.channels*m.bytes && m.rate >= 24000 && m.rate <= 384000
}
func (m *outputMix) reset() { m.phase = 0; m.count = 0; m.sum = 0; m.pcm = m.pcm[:0] }
func (m *outputMix) push(data []byte, send func([]byte)) {
	for len(data) >= m.stride {
		for i := 0; i < m.stride; i += m.bytes {
			if m.bytes == 4 {
				m.sum += float64(math.Float32frombits(binary.LittleEndian.Uint32(data[i:])))
			} else {
				m.sum += float64(int16(binary.LittleEndian.Uint16(data[i:]))) / 32768
			}
		}
		data = data[m.stride:]
		m.count += uint32(m.channels)
		m.phase += 24000
		if m.phase < m.rate {
			continue
		}
		sample := max(-1.0, min(1.0, m.sum/float64(m.count)))
		m.pcm = binary.LittleEndian.AppendUint16(m.pcm, uint16(int16(sample*32767)))
		m.phase -= m.rate
		m.sum = 0
		m.count = 0
		if len(m.pcm) == 960 {
			send(m.pcm)
			m.pcm = m.pcm[:0]
		}
	}
}
