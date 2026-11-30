//go:build darwin

package coreaudio

import (
	"math"
	"testing"
	"time"
)

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.02 }

func TestMixer(t *testing.T) {
	for _, flow := range []Flow{Render, Capture} {
		m, err := OpenMixer("", flow)
		if err == ErrNotFound {
			t.Logf("%s: no default device", flow)

			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		ch, _ := m.Channels()
		vol, verr := m.Volume()
		db, dberr := m.VolumeDB()
		lo, hi, rerr := m.Range()
		mute, merr := m.Mute()

		t.Logf("%s %q: %d ch, volume %v (%v), %v dB (%v), range %v..%v (%v), mute %v (%v)", flow, m.Device().Name, ch, vol, verr, db, dberr, lo, hi, rerr, mute, merr)

		if verr != nil {
			t.Logf("%s: no volume control", flow)
			m.Close()

			continue
		}

		events, err := m.Watch()
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = m.SetVolume(vol)
			if merr == nil {
				_ = m.SetMute(mute)
			}
		})

		target := float32(0.3)
		if near(vol, target) {
			target = 0.6
		}

		if err := m.SetVolume(target); err != nil {
			t.Fatal(err)
		}

		if v, _ := m.Volume(); !near(v, target) {
			t.Errorf("%s: volume %v after setting %v", flow, v, target)
		}

		select {
		case e := <-events:
			t.Logf("%s: event %+v", flow, e)
		case <-time.After(3 * time.Second):
			t.Errorf("%s: no volume event", flow)
		}

		if dberr == nil && rerr == nil {
			want := (lo + hi) / 2
			if err := m.SetVolumeDB(want); err != nil {
				t.Errorf("%s: set dB: %v", flow, err)
			} else if got, _ := m.VolumeDB(); math.Abs(float64(got-want)) > 1.5 {
				t.Errorf("%s: %v dB after setting %v", flow, got, want)
			}
		}

		if v, err := m.ChannelVolume(0); err == nil {
			if err := m.SetChannelVolume(0, v); err != nil {
				t.Errorf("%s: channel volume: %v", flow, err)
			}
		}

		if merr == nil {
			if err := m.SetMute(!mute); err != nil {
				t.Fatal(err)
			}

			if got, _ := m.Mute(); got == mute {
				t.Errorf("%s: mute stayed %v", flow, got)
			}

			if err := m.SetMute(mute); err != nil {
				t.Fatal(err)
			}
		}

		if err := m.SetVolume(vol); err != nil {
			t.Fatal(err)
		}

		if err := m.Close(); err != nil {
			t.Fatal(err)
		}

		if _, ok := <-events; ok {
			for range events {
			}
		}

		if _, err := m.Volume(); err != ErrClosed {
			t.Errorf("%s: volume after close: %v", flow, err)
		}
	}
}
