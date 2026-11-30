package outputs

import (
	"bytes"
	"encoding/binary"
	"math"
)

// TestSound returns a short three-note chime (C5, E5, G5) as a 16-bit
// stereo 44.1 kHz WAV, for "Play test sound" (§7.6). Generated rather
// than stored so there's no binary in the repository.
func TestSound() []byte {
	const rate = 44100
	notes := []float64{523.25, 659.25, 783.99}
	const noteLen, tail = 0.32, 0.9 // seconds
	n := int((noteLen*float64(len(notes)) + tail) * rate)
	pcm := make([]int16, 2*n)
	for i, f := range notes {
		start := int(float64(i) * noteLen * rate)
		for j := 0; start+j < n; j++ {
			t := float64(j) / rate
			env := math.Exp(-3.2*t) * math.Min(1, t*200) // soft attack, bell-like decay
			v := env * (math.Sin(2*math.Pi*f*t) + 0.3*math.Sin(4*math.Pi*f*t)) * 0.25
			s := int(v * 32767)
			for c := 0; c < 2; c++ {
				k := 2*(start+j) + c
				sum := int(pcm[k]) + s
				pcm[k] = int16(max(-32767, min(32767, sum)))
			}
		}
	}
	var b bytes.Buffer
	data := len(pcm) * 2
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + data))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1)) // PCM
	w(uint16(2)) // channels
	w(uint32(rate))
	w(uint32(rate * 4))
	w(uint16(4))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(data))
	w(pcm)
	return b.Bytes()
}
