package main

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestSystemAudioMix(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000} {
		header := make([]byte, 40)
		binary.LittleEndian.PutUint16(header, 0xfffe)
		header[2] = 2
		binary.LittleEndian.PutUint32(header[4:], uint32(rate))
		header[12] = 8
		header[14] = 32
		header[24] = 3
		mix, ok := newOutputMix(header)
		if !ok {
			t.Fatal("float extensible")
		}
		block := []byte{}
		for i := 0; i < rate; i++ {
			block = binary.LittleEndian.AppendUint32(block, math.Float32bits(0.25))
			block = binary.LittleEndian.AppendUint32(block, math.Float32bits(0.75))
		}
		packets := 0
		for len(block) > 0 {
			n := min(len(block), 137*8)
			mix.push(block[:n], func(p []byte) {
				packets++
				if len(p) != 960 || binary.LittleEndian.Uint16(p) != 16383 {
					t.Fatal("bad output")
				}
			})
			block = block[n:]
		}
		if packets != 50 || len(mix.pcm) != 0 {
			t.Fatal(rate, packets)
		}
	}
}
