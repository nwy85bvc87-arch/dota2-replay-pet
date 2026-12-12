// Command petsounds synthesizes the original desk pet effects and masters them with FFmpeg.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
)

const sampleRate = 32000

type waveform []float32

// blend adds a voice with a curved pitch glide and a short attack.
// Frequencies are in Hz and time values in seconds.
func (w waveform) blend(start, length, from, to, level, sparkle float64) {
	first := int(start * sampleRate)
	count := int(length * sampleRate)
	var phase float64
	for i := 0; i < count && first+i < len(w); i++ {
		t := float64(i) / sampleRate
		u := t / length
		phase += 2 * math.Pi * (to + (from-to)*math.Pow(1-u, 2)) / sampleRate
		attack := min(1, t/.004)
		env := attack * (1 - u) * math.Exp(-2.5*u)
		fm := math.Sin(phase*2.03) * sparkle * (1 - u)
		w[first+i] += float32(level * env * math.Sin(phase+fm))
	}
}

// noise adds a burst of band-shaped noise from a fixed seed.
func (w waveform) noise(start, length, level, color float64, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 97))
	first := int(start * sampleRate)
	count := int(length * sampleRate)
	var smooth float64
	for i := 0; i < count && first+i < len(w); i++ {
		t := float64(i) / sampleRate
		u := t / length
		smooth += color * (2*rng.Float64() - 1 - smooth)
		env := min(1, t/.007) * (1 - u) * math.Exp(-3*u)
		w[first+i] += float32(level * smooth * env)
	}
}

func main() {
	ffmpeg := flag.String("ffmpeg", "ffmpeg", "path to the FFmpeg executable")
	flag.Parse()
	output := filepath.Join("assets", "pet", "audio-v2")
	if err := os.MkdirAll(output, 0755); err != nil {
		log.Fatal(err)
	}
	effects := []struct {
		name   string
		length float64
		mix    func(waveform)
	}{
		{"talk", .075, func(w waveform) {
			w.blend(0, .068, 780, 660, .15, .17)
		}},
		{"smoke", .36, func(w waveform) {
			w.noise(0, .33, .9, .23, 41)
			w.blend(.002, .2, 320, 78, .28, .21)
			w.noise(.032, .3, .48, .08, 13)
		}},
		{"pop", .31, func(w waveform) {
			w.blend(0, .20, 195, 900, .42, .33)
			w.blend(.077, .17, 622, 932, .23, .19)
			w.blend(.13, .155, 1047, 1397, .18, .14)
		}},
		{"track", .38, func(w waveform) {
			w.noise(0, .325, .42, .38, 61)
			for i, t := range []float64{0, .085, .155, .215, .266} {
				f := 454 + float64(i)*31
				w.blend(t, .063, f, f*.8, .17, .57)
			}
		}},
		{"lower", .42, func(w waveform) {
			w.blend(0, .39, 830, 160, .25, .48)
			w.noise(.018, .39, .41, .30, 21)
		}},
		{"catch", .42, func(w waveform) {
			w.blend(0, .11, 550, 99, .57, .63)
			w.noise(0, .16, .8, .52, 31)
			w.blend(.082, .21, 784, 523, .29, .29)
			w.blend(.152, .23, 1047, 793, .24, .12)
		}},
		{"score", 1.21, func(w waveform) {
			for i, hz := range []float64{392, 440, 494, 587, 698} {
				at := float64(i) * .24
				w.blend(at, .175, hz*1.04, hz, .31, .44)
				w.blend(at+.006, .132, hz*2, hz*2, .085, .08)
			}
		}},
		{"crown", .93, func(w waveform) {
			for i, hz := range []float64{523.25, 659.25, 783.99, 1046.50} {
				at := float64(i) * .115
				w.blend(at, .52, hz, hz, .28, .26)
				w.blend(at, .46, hz*2, hz*2, .075, .07)
			}
		}},
	}
	for _, effect := range effects {
		w := make(waveform, int(effect.length*sampleRate))
		effect.mix(w)
		pcm, err := master(*ffmpeg, w)
		if err != nil {
			log.Fatalf("%s: %v", effect.name, err)
		}
		if err := os.WriteFile(filepath.Join(output, effect.name+".wav"), wav(pcm), 0644); err != nil {
			log.Fatal(err)
		}
	}
}

func master(ffmpeg string, w waveform) ([]byte, error) {
	raw, err := binary.Append(nil, binary.LittleEndian, []float32(w))
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "f32le", "-ar", "32000", "-ac", "1",
		"-i", "pipe:0", "-af", "highpass=f=65,lowpass=f=6500,alimiter=limit=0.78:attack=2:release=30:level=false:latency=true",
		"-f", "s16le", "pipe:1")
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stderr = &stderr
	pcm, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("FFmpeg: %w %s", err, stderr.String())
	}
	if len(pcm) != len(w)*2 {
		return nil, fmt.Errorf("FFmpeg changed the effect duration")
	}
	return pcm, nil
}

func wav(pcm []byte) []byte {
	header := make([]byte, 44)
	copy(header, "RIFF")
	copy(header[8:], "WAVEfmt ")
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[4:], uint32(36+len(pcm)))
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], sampleRate)
	binary.LittleEndian.PutUint32(header[28:], 2*sampleRate)
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	binary.LittleEndian.PutUint32(header[40:], uint32(len(pcm)))
	return append(header, pcm...)
}
