//go:build darwin

package coreaudio

import (
	"encoding/binary"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func sine(c Config, freq float64, d time.Duration) []byte {
	frames := int(d.Seconds() * float64(c.Rate))
	b := make([]byte, frames*c.FrameSize())

	for i := range frames {
		v := 0.2 * math.Sin(2*math.Pi*freq*float64(i)/float64(c.Rate))

		for ch := range c.Channels {
			off := (i*c.Channels + ch) * c.Format.Bytes()

			switch c.Format {
			case F32:
				binary.LittleEndian.PutUint32(b[off:], math.Float32bits(float32(v)))
			case S16:
				binary.LittleEndian.PutUint16(b[off:], uint16(int16(v*32767)))
			case S32:
				binary.LittleEndian.PutUint32(b[off:], uint32(int32(v*math.MaxInt32)))
			case S24:
				x := int32(v * 8388607)
				b[off], b[off+1], b[off+2] = byte(x), byte(x>>8), byte(x>>16)
			case S24In32:
				binary.LittleEndian.PutUint32(b[off:], uint32(int32(v*8388607))<<8)
			}
		}
	}

	return b
}

func TestPlayback(t *testing.T) {
	if _, err := DefaultDevice(Render); err != nil {
		t.Skipf("no output device: %v", err)
	}

	for _, c := range []Config{
		{},
		{Rate: 44100, Channels: 2, Format: S16},
		{Rate: 48000, Channels: 1, Format: S24},
		{Rate: 96000, Channels: 2, Format: S24In32},
		{Rate: 22050, Channels: 2, Format: S32},
	} {
		s, err := OpenPlayback("", c)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}

		cfg := s.Config()
		pcm := sine(cfg, 440, 300*time.Millisecond)
		start := time.Now()

		if _, err := s.Write(pcm); err != nil {
			t.Fatal(err)
		}

		if err := s.Drain(); err != nil {
			t.Fatal(err)
		}

		elapsed := time.Since(start)
		lat, _ := s.Latency()

		t.Logf("%+v: 300 ms in %v, position %d, xruns %d, latency %v", cfg, elapsed.Round(time.Millisecond), s.Position(), s.Xruns(), lat)

		if elapsed < 250*time.Millisecond || elapsed > 2*time.Second {
			t.Errorf("%+v: 300 ms of audio took %v", cfg, elapsed)
		}

		if s.Xruns() != 0 {
			t.Errorf("%+v: %d underflows", cfg, s.Xruns())
		}

		if _, err := s.Read(make([]byte, 8)); err != ErrWrongDirection {
			t.Errorf("read on playback: %v", err)
		}

		if _, err := s.Write(pcm[:1]); err != ErrPartialFrame {
			t.Errorf("partial frame: %v", err)
		}

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		if _, err := s.Write(pcm); err != ErrClosed {
			t.Errorf("write after close: %v", err)
		}
	}
}

func TestPlaybackClose(t *testing.T) {
	s, err := OpenPlayback("", Config{Buffer: 50 * time.Millisecond})
	if err != nil {
		t.Skipf("no output: %v", err)
	}

	done := make(chan error, 1)

	go func() {
		_, err := s.Write(sine(s.Config(), 330, 5*time.Second))
		done <- err
	}()

	time.Sleep(300 * time.Millisecond)

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err != ErrClosed {
			t.Errorf("blocked write after close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write still blocked after close")
	}
}

func skipInputOnCI(t *testing.T) {
	t.Helper()

	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("CI runners cannot answer the recording permission prompt")
	}
}

func TestCapture(t *testing.T) {
	skipInputOnCI(t)

	d, err := DefaultDevice(Capture)
	if err != nil {
		t.Skipf("no input device: %v", err)
	}

	s, err := OpenCapture("", Config{})
	if err == ErrPermission {
		p, _ := CapturePermission()
		t.Skipf("microphone permission %s", p)
	}

	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	c := s.Config()
	buf := make([]byte, c.Rate/2*c.FrameSize())
	start := time.Now()

	if _, err := s.Read(buf); err != nil {
		t.Fatal(err)
	}

	elapsed := time.Since(start)

	var peak float32

	for i := 0; i+4 <= len(buf); i += 4 {
		v := math.Float32frombits(binary.LittleEndian.Uint32(buf[i:]))
		peak = max(peak, float32(math.Abs(float64(v))))
	}

	t.Logf("%s %+v: 500 ms in %v, peak %v, position %d, xruns %d", d.Name, c, elapsed.Round(time.Millisecond), peak, s.Position(), s.Xruns())

	if elapsed < 300*time.Millisecond || elapsed > 3*time.Second {
		t.Errorf("500 ms of audio took %v", elapsed)
	}

	if p, _ := CapturePermission(); p != PermissionGranted {
		t.Logf("microphone permission %s: silence expected", p)
	} else if peak == 0 {
		t.Error("only digital silence")
	}

	if _, err := OpenCapture("", Config{Rate: int(d.Rate) / 2}); err != ErrUnsupportedFormat {
		t.Errorf("capture at half the device rate: %v", err)
	}
}

func TestDeviceRemoved(t *testing.T) {
	for _, flow := range []Flow{Render, Capture} {
		if flow == Capture && os.Getenv("GITHUB_ACTIONS") != "" {
			t.Log("capture skipped on CI")

			continue
		}

		d, err := DefaultDevice(flow)
		if err != nil {
			t.Logf("%s: no device", flow)

			continue
		}

		uid := "coreaudio-test-removed-" + flow.String() + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)

		id, err := createAggregate(aggregateConfig{uid: uid, name: "coreaudio test removed", subdevices: []string{d.ID}, main: d.ID, private: true})
		if err != nil {
			t.Fatal(err)
		}

		waitListed(t, uid, flow)

		var s *Stream
		if flow == Render {
			s, err = OpenPlayback(uid, Config{})
		} else {
			s, err = OpenCapture(uid, Config{})
		}

		if err != nil {
			_ = destroyAggregate(id)
			t.Fatalf("%s: open on the aggregate: %v", flow, err)
		}

		done := make(chan error, 1)

		go func() {
			var err error
			if flow == Render {
				_, err = s.Write(sine(s.Config(), 550, 5*time.Second))
			} else {
				_, err = s.Read(make([]byte, 5*s.Config().Rate*s.Config().FrameSize()))
			}
			done <- err
		}()

		time.Sleep(300 * time.Millisecond)

		if err := destroyAggregate(id); err != nil {
			t.Fatal(err)
		}

		select {
		case err := <-done:
			if err != ErrDeviceInvalidated {
				t.Errorf("%s: blocked call after removal: %v", flow, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: still blocked after the device went away", flow)
		}

		if _, err := s.Latency(); err != ErrDeviceInvalidated {
			t.Errorf("%s: latency after removal: %v", flow, err)
		}

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStress(t *testing.T) {
	p, err := OpenPlayback("", Config{Buffer: 40 * time.Millisecond})
	if err != nil {
		t.Skipf("no output: %v", err)
	}
	defer p.Close()

	var c *Stream
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Log("capture skipped on CI")
	} else if s, err := OpenCapture("", Config{}); err == nil {
		c = s
		defer c.Close()

		go func() {
			buf := make([]byte, c.Config().Rate/50*c.Config().FrameSize())
			for {
				if _, err := c.Read(buf); err != nil {
					return
				}
			}
		}()
	}

	sigs := make(chan os.Signal, 64)
	signal.Notify(sigs, syscall.SIGUSR1)
	defer signal.Stop(sigs)

	stop := make(chan struct{})

	var got atomic.Int64

	go func() {
		for {
			select {
			case <-sigs:
				got.Add(1)
			case <-stop:
				return
			}
		}
	}()

	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				_ = syscall.Kill(os.Getpid(), syscall.SIGUSR1)
				_ = make([]byte, 64<<10)
				runtime.Gosched()
			}
		}
	}()

	pcm := sine(p.Config(), 220, 2*time.Second)

	if _, err := p.Write(pcm); err != nil {
		t.Fatal(err)
	}

	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}

	close(stop)

	t.Logf("2 s under a signal storm: %d signals handled, playback xruns %d", got.Load(), p.Xruns())

	if c != nil {
		t.Logf("capture alongside: position %d, xruns %d", c.Position(), c.Xruns())
	}

	if got.Load() == 0 {
		t.Error("no signals delivered")
	}
}

func TestLongPlayback(t *testing.T) {
	if os.Getenv("COREAUDIO_LONG") == "" {
		t.Skip("set COREAUDIO_LONG=1 for the long run")
	}

	p, err := OpenPlayback("", Config{Buffer: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	chunk := sine(p.Config(), 330, 10*time.Millisecond)
	maxLat := time.Duration(0)

	for i := range 6000 {
		if _, err := p.Write(chunk); err != nil {
			t.Fatal(err)
		}

		if i%500 == 0 {
			lat, _ := p.Latency()
			maxLat = max(maxLat, lat)
		}
	}

	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}

	t.Logf("60 s with a 20 ms buffer: xruns %d, max latency %v, position %d", p.Xruns(), maxLat, p.Position())

	if p.Xruns() != 0 {
		t.Errorf("%d underflows", p.Xruns())
	}

	if maxLat > 60*time.Millisecond {
		t.Errorf("latency up to %v with a 20 ms buffer", maxLat)
	}
}

func TestLayout(t *testing.T) {
	var s rtState
	var e eventRing
	var b permissionBlock

	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"rtState.buf", unsafe.Offsetof(s.buf), 0},
		{"rtState.mask", unsafe.Offsetof(s.mask), 8},
		{"rtState.write", unsafe.Offsetof(s.write), 16},
		{"rtState.read", unsafe.Offsetof(s.read), 24},
		{"rtState.sem", unsafe.Offsetof(s.sem), 32},
		{"rtState.xruns", unsafe.Offsetof(s.xruns), 40},
		{"rtState.frames", unsafe.Offsetof(s.frames), 48},
		{"rtState.thread", unsafe.Offsetof(s.thread), 56},
		{"rtState.frameSize", unsafe.Offsetof(s.frameSize), 64},
		{"rtState.unit", unsafe.Offsetof(s.unit), 72},
		{"rtState.status", unsafe.Offsetof(s.status), 80},
		{"rtState.scratch", unsafe.Offsetof(s.scratch), 88},
		{"rtState.scratchLen", unsafe.Offsetof(s.scratchLen), 96},
		{"rtState.abl", unsafe.Offsetof(s.abl), 104},
		{"rtState.abl.size", unsafe.Offsetof(s.abl) + unsafe.Offsetof(s.abl.size), 116},
		{"rtState.abl.data", unsafe.Offsetof(s.abl) + unsafe.Offsetof(s.abl.data), 120},
		{"rtState.counting", unsafe.Offsetof(s.counting), 128},
		{"eventRing.write", unsafe.Offsetof(e.write), 8},
		{"eventRing.read", unsafe.Offsetof(e.read), 16},
		{"eventRing.dropped", unsafe.Offsetof(e.dropped), 24},
		{"eventRing.sem", unsafe.Offsetof(e.sem), 32},
		{"eventRing.slots", unsafe.Offsetof(e.slots), 40},
		{"rawEvent size", unsafe.Sizeof(rawEvent{}), 16},
		{"permissionBlock.invoke", unsafe.Offsetof(b.invoke), 16},
		{"permissionBlock.answer", unsafe.Offsetof(b.answer), 32},
		{"permissionBlock.sem", unsafe.Offsetof(b.sem), 40},
		{"streamDescription size", unsafe.Sizeof(streamDescription{}), 40},
		{"address size", unsafe.Sizeof(address{}), 12},
	} {
		if c.got != c.want {
			t.Errorf("%s at %d, the assembly uses %d", c.name, c.got, c.want)
		}
	}
}
