//go:build darwin

package coreaudio

import (
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"
)

func noise(frames, channels int) []byte {
	b := make([]byte, frames*channels*4)
	x := uint32(12345)

	for i := 0; i < len(b); i += 4 {
		x = x*1664525 + 1013904223
		v := float32(int32(x)>>8) / float32(1<<24)
		binary.LittleEndian.PutUint32(b[i:], math.Float32bits(v))
	}

	return b
}

func tones(frames, rate int) []float32 {
	v := make([]float32, 2*frames)

	fade := rate / 50

	for i := range frames {
		x := float64(i) / float64(rate)
		g := 1.0

		if edge := min(i, frames-1-i); edge < fade {
			g = 0.5 - 0.5*math.Cos(math.Pi*float64(edge)/float64(fade))
		}

		v[2*i] = float32(g * (0.2*math.Sin(2*math.Pi*441*x) + 0.1*math.Sin(2*math.Pi*1234*x+1)))
		v[2*i+1] = float32(g * (0.2*math.Sin(2*math.Pi*660*x+2) + 0.1*math.Sin(2*math.Pi*5000*x)))
	}

	return v
}

func floats(b []byte) []float32 {
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}

	return v
}

func bytesOf(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}

	return b
}

func align(rec, sig []float32) (int, float64) {
	best, bestOff := -1.0, 0
	n := min(len(sig), 9600)

	for off := 0; off+len(sig) <= len(rec); off += 2 {
		var rs, ss, rr float64

		for i := 0; i < n; i++ {
			rs += float64(rec[off+i]) * float64(sig[i])
			ss += float64(sig[i]) * float64(sig[i])
			rr += float64(rec[off+i]) * float64(rec[off+i])
		}

		if c := rs / math.Sqrt(ss*rr+1e-20); c > best {
			best, bestOff = c, off
		}
	}

	return bestOff, best
}

func TestLoopback(t *testing.T) {
	skipInputOnCI(t)

	out, err := DefaultDevice(Render)
	if err != nil {
		t.Skipf("no output device: %v", err)
	}

	lb, err := OpenLoopback(Config{Channels: 2, Format: F32}, os.Getpid())
	if err == ErrPermission || err == ErrNotSupported {
		t.Skipf("loopback: %v", err)
	}

	if err != nil {
		t.Fatal(err)
	}
	defer lb.Close()

	c := lb.Config()
	t.Logf("loopback %+v on %q", c, lb.Device().Name)

	p, err := OpenPlayback(out.ID, Config{Rate: c.Rate, Channels: 2, Format: F32})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	sig := tones(c.Rate/2, c.Rate)
	rec := make([]byte, c.Rate*3/2*c.FrameSize())
	got := make(chan error, 1)

	go func() {
		_, err := lb.Read(rec)
		got <- err
	}()

	time.Sleep(100 * time.Millisecond)

	if _, err := p.Write(append(make([]byte, c.Rate/4*c.FrameSize()), bytesOf(sig)...)); err != nil {
		t.Fatal(err)
	}

	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("loopback read did not complete")
	}

	xruns := lb.Xruns()

	r := floats(rec)
	off, corr := align(r, sig)

	if p, _ := CapturePermission(); corr < 0.5 {
		t.Skipf("signal not recorded (correlation %.3f); system audio recording permission? microphone %s", corr, p)
	}

	var maxDiff, rs, ss, es float64

	for i := range sig {
		d := float64(r[off+i] - sig[i])
		maxDiff = max(maxDiff, math.Abs(d))
		es += d * d
		rs += float64(r[off+i]) * float64(r[off+i])
		ss += float64(sig[i]) * float64(sig[i])
	}

	gain := math.Sqrt(rs / ss)
	rms := math.Sqrt(es / float64(len(sig)))

	t.Logf("signal at frame %d, correlation %.6f, gain %.5f, rms error %.6f, max %.6f, xruns %d/%d", off/2, corr, gain, rms, maxDiff, p.Xruns(), xruns)

	if corr < 0.9999 || math.Abs(gain-1) > 0.01 || rms > 0.01 || maxDiff > 0.05 || xruns != 0 {
		t.Errorf("loopback differs from playback")
	}
}
