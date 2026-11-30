//go:build darwin

package coreaudio

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"
)

func profilerDevices(t *testing.T) (in, out map[string]int) {
	t.Helper()

	b, err := exec.Command("system_profiler", "-json", "SPAudioDataType").Output()
	if err != nil {
		t.Skipf("system_profiler: %v", err)
	}

	var v struct {
		Audio []struct {
			Items []struct {
				Name   string `json:"_name"`
				In     int    `json:"coreaudio_device_input"`
				Out    int    `json:"coreaudio_device_output"`
				InStr  string `json:"coreaudio_input_source"`
				OutStr string `json:"coreaudio_output_source"`
			} `json:"_items"`
		} `json:"SPAudioDataType"`
	}

	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}

	in, out = map[string]int{}, map[string]int{}

	for _, a := range v.Audio {
		for _, d := range a.Items {
			if d.In > 0 {
				in[d.Name] = d.In
			}

			if d.Out > 0 {
				out[d.Name] = d.Out
			}
		}
	}

	return in, out
}

func TestDevices(t *testing.T) {
	wantIn, wantOut := profilerDevices(t)

	for flow, want := range map[Flow]map[string]int{Capture: wantIn, Render: wantOut} {
		ds, err := Devices(flow)
		if err != nil {
			t.Fatal(err)
		}

		got := map[string]int{}

		for _, d := range ds {
			t.Logf("%s: %q %q by %q, %s, %d ch, %v Hz", flow, d.ID, d.Name, d.Manufacturer, d.Transport, d.Channels, d.Rate)
			got[d.Name] = d.Channels

			if d.ID == "" || d.Rate <= 0 || d.Flow != flow {
				t.Errorf("%s: incomplete %+v", flow, d)
			}
		}

		if len(got) != len(want) {
			t.Errorf("%s: %v, system_profiler %v", flow, got, want)
		}

		for name, ch := range want {
			if got[name] != ch {
				t.Errorf("%s: %q has %d channels, system_profiler %d", flow, name, got[name], ch)
			}
		}

		if len(ds) == 0 {
			continue
		}

		def, err := DefaultDevice(flow)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.ContainsFunc(ds, func(d Device) bool { return d.ID == def.ID }) {
			t.Errorf("%s: default %q not listed", flow, def.ID)
		}

		if d, err := lookup(def.ID, flow); err != nil || d.object != def.object {
			t.Errorf("%s: lookup %q: %v", flow, def.ID, err)
		}
	}

	if _, err := lookup("no such device", Render); err != ErrNotFound {
		t.Errorf("missing device: %v", err)
	}
}

func waitDeviceEvent(t *testing.T, w *DeviceWatcher, want DeviceEvent) {
	t.Helper()

	timeout := time.After(5 * time.Second)

	for {
		select {
		case e := <-w.C:
			t.Logf("event %s %q %s", e.Kind, e.ID, e.Flow)

			if e.Kind == want.Kind && e.ID == want.ID {
				return
			}
		case <-timeout:
			t.Fatalf("no %s event for %q", want.Kind, want.ID)
		}
	}
}

func testAggregate(t *testing.T, name string) (uint32, string) {
	return testAggregateVisible(t, name, true)
}

func testAggregateVisible(t *testing.T, name string, private bool) (uint32, string) {
	t.Helper()

	out, err := DefaultDevice(Render)
	if err != nil {
		t.Skipf("no output device: %v", err)
	}

	uid := "coreaudio-test-" + name
	if private {
		uid += "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}

	id, err := createAggregate(aggregateConfig{uid: uid, name: "coreaudio test " + name, subdevices: []string{out.ID}, main: out.ID, private: private})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = destroyAggregate(id) })

	waitListed(t, uid, Render)

	return id, uid
}

func waitListed(t *testing.T, uid string, flow Flow) {
	t.Helper()

	for start := time.Now(); time.Since(start) < 3*time.Second; time.Sleep(10 * time.Millisecond) {
		if _, err := lookup(uid, flow); err == nil {
			return
		}
	}

	t.Fatalf("%s %q never listed", flow, uid)
}

func TestWatchDevices(t *testing.T) {
	w, err := WatchDevices()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	id, uid := testAggregate(t, "watch")

	waitDeviceEvent(t, w, DeviceEvent{Kind: DeviceAdded, ID: uid})

	ds, _ := Devices(Render)
	if !slices.ContainsFunc(ds, func(d Device) bool { return d.ID == uid && d.Transport == Transport(fourcc("grup")) }) {
		t.Errorf("aggregate %q not listed as an aggregate output", uid)
	}

	if err := destroyAggregate(id); err != nil {
		t.Fatal(err)
	}

	waitDeviceEvent(t, w, DeviceEvent{Kind: DeviceRemoved, ID: uid})

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	if _, ok := <-w.C; ok {
		t.Error("C not closed")
	}
}

func TestDefaultDeviceChange(t *testing.T) {
	old, err := DefaultDevice(Render)
	if err != nil {
		t.Skipf("no output device: %v", err)
	}

	w, err := WatchDevices()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	_, uid := testAggregateVisible(t, "default", false)

	t.Cleanup(func() { _ = SetDefaultDevice(old.ID, Render) })

	waitDeviceEvent(t, w, DeviceEvent{Kind: DeviceAdded, ID: uid})

	if err := SetDefaultDevice(uid, Render); err != nil {
		t.Fatal(err)
	}

	waitDeviceEvent(t, w, DeviceEvent{Kind: DefaultDeviceChanged, ID: uid})

	if d, err := DefaultDevice(Render); err != nil || d.ID != uid {
		t.Errorf("default %q, %v", d.ID, err)
	}

	if err := SetDefaultDevice(old.ID, Render); err != nil {
		t.Fatal(err)
	}

	waitDeviceEvent(t, w, DeviceEvent{Kind: DefaultDeviceChanged, ID: old.ID})
}
