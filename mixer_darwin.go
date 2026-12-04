//go:build darwin

package coreaudio

import (
	"sync"
	"unsafe"
)

// Mixer controls the volume and mute state of one device direction.
type Mixer struct {
	dev   Device
	scope uint32

	mu     sync.Mutex
	events chan VolumeEvent
	sub    int
	closed bool
}

// VolumeEvent is a change of a device's volume or mute state.
type VolumeEvent struct {
	Volume   float32
	Mute     bool
	Channels []float32
}

// OpenMixer opens the controls of a device, the default one of flow when id is empty.
func OpenMixer(id string, flow Flow) (*Mixer, error) {
	if err := loaded(); err != nil {
		return nil, err
	}

	d, err := lookup(id, flow)
	if err != nil {
		return nil, err
	}

	return &Mixer{dev: d, scope: flow.scope()}, nil
}

// Device is the device the mixer controls.
func (m *Mixer) Device() Device { return m.dev }

// Channels is the number of channels in the mixer's direction.
func (m *Mixer) Channels() (int, error) {
	if err := m.alive(); err != nil {
		return 0, err
	}

	return channels(m.dev.object, m.scope), nil
}

func (m *Mixer) alive() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return ErrClosed
	}

	return nil
}

func (m *Mixer) addr(selector string, element uint32) address {
	return address{fourcc(selector), m.scope, element}
}

func (m *Mixer) elements(selector string) []uint32 {
	if hasProperty(m.dev.object, m.addr(selector, 0)) {
		return []uint32{0}
	}

	var out []uint32

	for e := uint32(1); e <= uint32(channels(m.dev.object, m.scope)); e++ {
		if hasProperty(m.dev.object, m.addr(selector, e)) {
			out = append(out, e)
		}
	}

	return out
}

func (m *Mixer) getAll(selector string) ([]float32, error) {
	es := m.elements(selector)
	if len(es) == 0 {
		return nil, OSStatus(fourcc("who?"))
	}

	v := make([]float32, len(es))

	for i, e := range es {
		var err error
		if v[i], err = getF32(m.dev.object, m.addr(selector, e)); err != nil {
			return nil, err
		}
	}

	return v, nil
}

func (m *Mixer) setAll(selector string, v float32) error {
	es := m.elements(selector)
	if len(es) == 0 {
		return OSStatus(fourcc("who?"))
	}

	for _, e := range es {
		if err := setF32(m.dev.object, m.addr(selector, e), v); err != nil {
			return err
		}
	}

	return nil
}

func average(v []float32) float32 {
	var s float32
	for _, x := range v {
		s += x
	}

	return s / float32(len(v))
}

func (m *Mixer) serviceF32(a address) (float32, error) {
	var v float32
	size := uint32(4)
	err := status(fnAudioHardwareServiceGetPropertyData, uintptr(m.dev.object), uintptr(unsafe.Pointer(&a)), 0, 0, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&v)))

	return v, err
}

// Volume is the main volume as a scalar from 0 to 1.
func (m *Mixer) Volume() (float32, error) {
	if err := m.alive(); err != nil {
		return 0, err
	}

	if v, err := m.serviceF32(m.addr("vmvc", 0)); err == nil {
		return v, nil
	}

	v, err := m.getAll("volm")
	if err != nil {
		return 0, err
	}

	return average(v), nil
}

// SetVolume sets the main volume as a scalar from 0 to 1, keeping the balance.
func (m *Mixer) SetVolume(v float32) error {
	if err := m.alive(); err != nil {
		return err
	}

	v = min(max(v, 0), 1)
	a := m.addr("vmvc", 0)

	if boolean(call(fnAudioHardwareServiceHasProperty, uintptr(m.dev.object), uintptr(unsafe.Pointer(&a)))) {
		return status(fnAudioHardwareServiceSetPropertyData, uintptr(m.dev.object), uintptr(unsafe.Pointer(&a)), 0, 0, 4, uintptr(unsafe.Pointer(&v)))
	}

	return m.setAll("volm", v)
}

// VolumeDB is the main volume in decibels.
func (m *Mixer) VolumeDB() (float32, error) {
	if err := m.alive(); err != nil {
		return 0, err
	}

	v, err := m.getAll("vold")
	if err != nil {
		return 0, err
	}

	return average(v), nil
}

// SetVolumeDB sets the main volume in decibels, within Range.
func (m *Mixer) SetVolumeDB(db float32) error {
	if err := m.alive(); err != nil {
		return err
	}

	es := m.elements("vold")
	if len(es) == 0 {
		return OSStatus(fourcc("who?"))
	}

	if settable(m.dev.object, m.addr("vold", es[0])) {
		return m.setAll("vold", db)
	}

	v := db
	if _, err := getProperty(m.dev.object, m.addr("db2v", es[0]), unsafe.Pointer(&v), 4); err != nil {
		return err
	}

	return m.SetVolume(v)
}

// Range is the volume range in decibels.
func (m *Mixer) Range() (minDB, maxDB float32, err error) {
	if err := m.alive(); err != nil {
		return 0, 0, err
	}

	es := m.elements("vdb#")
	if len(es) == 0 {
		return 0, 0, OSStatus(fourcc("who?"))
	}

	var r [2]float64
	if _, err := getProperty(m.dev.object, m.addr("vdb#", es[0]), unsafe.Pointer(&r), 16); err != nil {
		return 0, 0, err
	}

	return float32(r[0]), float32(r[1]), nil
}

// ChannelVolume is the volume of one channel as a scalar from 0 to 1.
func (m *Mixer) ChannelVolume(ch int) (float32, error) {
	if err := m.alive(); err != nil {
		return 0, err
	}

	return getF32(m.dev.object, m.addr("volm", uint32(ch+1)))
}

// SetChannelVolume sets the volume of one channel as a scalar from 0 to 1.
func (m *Mixer) SetChannelVolume(ch int, v float32) error {
	if err := m.alive(); err != nil {
		return err
	}

	return setF32(m.dev.object, m.addr("volm", uint32(ch+1)), min(max(v, 0), 1))
}

// Mute reports whether the device is muted.
func (m *Mixer) Mute() (bool, error) {
	if err := m.alive(); err != nil {
		return false, err
	}

	es := m.elements("mute")
	if len(es) == 0 {
		return false, OSStatus(fourcc("who?"))
	}

	for _, e := range es {
		v, err := getU32(m.dev.object, m.addr("mute", e))
		if err != nil || v == 0 {
			return false, err
		}
	}

	return true, nil
}

// SetMute mutes or unmutes the device.
func (m *Mixer) SetMute(mute bool) error {
	if err := m.alive(); err != nil {
		return err
	}

	var v uint32
	if mute {
		v = 1
	}

	es := m.elements("mute")
	if len(es) == 0 {
		return OSStatus(fourcc("who?"))
	}

	for _, e := range es {
		if err := setU32(m.dev.object, m.addr("mute", e), v); err != nil {
			return err
		}
	}

	return nil
}

func (m *Mixer) state() VolumeEvent {
	var e VolumeEvent

	e.Volume, _ = m.Volume()
	e.Mute, _ = m.Mute()

	n, _ := m.Channels()
	for ch := range n {
		if v, err := m.ChannelVolume(ch); err == nil {
			e.Channels = append(e.Channels, v)
		}
	}

	return e
}

var volumeSelectors = []string{"volm", "mute"}

// Watch reports volume and mute changes; events are dropped while the channel is full.
func (m *Mixer) Watch() (<-chan VolumeEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrClosed
	}

	if m.events != nil {
		return m.events, nil
	}

	n := notifications()

	for i, s := range volumeSelectors {
		if err := n.listen(m.dev.object, anyAddress(s)); err != nil {
			for _, p := range volumeSelectors[:i] {
				n.unlisten(m.dev.object, anyAddress(p))
			}

			return nil, err
		}
	}

	m.events = make(chan VolumeEvent, 16)
	m.sub = n.subscribe(m.event)

	return m.events, nil
}

func (m *Mixer) event(e rawEvent) {
	if e != resync {
		if e.object != m.dev.object || (e.scope != m.scope && e.scope != scopeGlobal) {
			return
		}

		if e.selector != fourcc("volm") && e.selector != fourcc("mute") {
			return
		}
	}

	ev := m.state()

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.events == nil {
		return
	}

	select {
	case m.events <- ev:
	default:
	}
}

// Close releases the mixer and closes the Watch channel.
func (m *Mixer) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()

		return nil
	}

	m.closed = true
	events := m.events
	m.events = nil
	m.mu.Unlock()

	if events != nil {
		n := notifications()
		n.unsubscribe(m.sub)

		for _, s := range volumeSelectors {
			n.unlisten(m.dev.object, anyAddress(s))
		}

		close(events)
	}

	return nil
}
