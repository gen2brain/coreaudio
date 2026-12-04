//go:build darwin

package coreaudio

import (
	"slices"
	"strconv"
	"sync"
	"unsafe"
)

// Flow is the direction of an audio device.
type Flow int

// Device directions.
const (
	Render Flow = iota
	Capture
)

// String returns the direction name.
func (f Flow) String() string {
	if f == Capture {
		return "capture"
	}

	return "render"
}

func (f Flow) scope() uint32 {
	if f == Capture {
		return scopeInput
	}

	return scopeOutput
}

// Transport is how a device is connected.
type Transport uint32

var transportNames = map[Transport]string{
	0: "unknown", Transport(fourcc("bltn")): "built-in", Transport(fourcc("grup")): "aggregate",
	Transport(fourcc("virt")): "virtual", Transport(fourcc("pci ")): "PCI", Transport(fourcc("usb ")): "USB",
	Transport(fourcc("1394")): "FireWire", Transport(fourcc("blue")): "Bluetooth", Transport(fourcc("blea")): "Bluetooth LE",
	Transport(fourcc("hdmi")): "HDMI", Transport(fourcc("dprt")): "DisplayPort", Transport(fourcc("airp")): "AirPlay",
	Transport(fourcc("eavb")): "AVB", Transport(fourcc("thun")): "Thunderbolt",
	Transport(fourcc("ccwd")): "Continuity Capture wired", Transport(fourcc("ccwl")): "Continuity Capture wireless",
}

// String returns the transport name.
func (t Transport) String() string {
	if n, ok := transportNames[t]; ok {
		return n
	}

	return "transport " + strconv.FormatUint(uint64(t), 16)
}

// Device describes an audio device in one direction.
type Device struct {
	// ID is the device UID, stable across reboots.
	ID string
	// Name is the device name.
	Name         string
	Manufacturer string
	Flow         Flow
	Transport    Transport
	// Channels is the number of channels in Flow's direction.
	Channels int
	// Rate is the nominal sample rate.
	Rate float64

	object uint32
}

func channels(obj uint32, scope uint32) int {
	b, err := getBytes(obj, prop("slay", scope))
	if err != nil || len(b) < 4 {
		return 0
	}

	n := int(*(*uint32)(unsafe.Pointer(&b[0])))
	total := 0

	for i := 0; i < n && 8+16*i+4 <= len(b); i++ {
		total += int(*(*uint32)(unsafe.Pointer(&b[8+16*i])))
	}

	return total
}

func describe(obj uint32, f Flow) (Device, error) {
	uid, err := getString(obj, prop("uid ", scopeGlobal))
	if err != nil {
		return Device{}, err
	}

	d := Device{ID: uid, Flow: f, object: obj, Channels: channels(obj, f.scope())}
	d.Name, _ = getString(obj, prop("lnam", scopeGlobal))
	d.Manufacturer, _ = getString(obj, prop("lmak", scopeGlobal))

	t, _ := getU32(obj, prop("tran", scopeGlobal))
	d.Transport = Transport(t)
	d.Rate, _ = getF64(obj, prop("nsrt", scopeGlobal))

	return d, nil
}

// Devices returns the devices with channels in a direction.
func Devices(flow Flow) ([]Device, error) {
	if err := loaded(); err != nil {
		return nil, err
	}

	ids, err := getIDs(systemObject, prop("dev#", scopeGlobal))
	if err != nil {
		return nil, err
	}

	var out []Device

	for _, id := range ids {
		if channels(id, flow.scope()) == 0 {
			continue
		}

		d, err := describe(id, flow)
		if err != nil {
			continue
		}

		out = append(out, d)
	}

	return out, nil
}

func defaultSelector(flow Flow) string {
	if flow == Capture {
		return "dIn "
	}

	return "dOut"
}

// DefaultDevice returns the default device of a direction.
func DefaultDevice(flow Flow) (Device, error) {
	if err := loaded(); err != nil {
		return Device{}, err
	}

	id, err := getU32(systemObject, prop(defaultSelector(flow), scopeGlobal))
	if err != nil {
		return Device{}, err
	}

	if id == 0 {
		return Device{}, ErrNotFound
	}

	return describe(id, flow)
}

// SetDefaultDevice makes a device the default of a direction.
func SetDefaultDevice(id string, flow Flow) error {
	if err := loaded(); err != nil {
		return err
	}

	d, err := lookup(id, flow)
	if err != nil {
		return err
	}

	return setU32(systemObject, prop(defaultSelector(flow), scopeGlobal), d.object)
}

func lookup(id string, flow Flow) (Device, error) {
	if id == "" {
		return DefaultDevice(flow)
	}

	ds, err := Devices(flow)
	if err != nil {
		return Device{}, err
	}

	for _, d := range ds {
		if d.ID == id {
			return d, nil
		}
	}

	return Device{}, ErrNotFound
}

// DeviceEventKind is the kind of a device notification.
type DeviceEventKind int

// Device notification kinds.
const (
	DeviceAdded DeviceEventKind = iota
	DeviceRemoved
	DefaultDeviceChanged
)

// String returns the kind name.
func (k DeviceEventKind) String() string {
	switch k {
	case DeviceAdded:
		return "added"
	case DeviceRemoved:
		return "removed"
	}

	return "default changed"
}

// DeviceEvent is a change of the system's audio devices.
type DeviceEvent struct {
	// Kind is what changed.
	Kind DeviceEventKind
	// ID is the device UID, empty when a default device went away.
	ID string
	// Flow is the direction, for DefaultDeviceChanged.
	Flow Flow
}

// DeviceWatcher delivers device notifications until closed.
type DeviceWatcher struct {
	C <-chan DeviceEvent

	c        chan DeviceEvent
	sub      int
	mu       sync.Mutex
	known    map[uint32]string
	defaults [2]string
	once     sync.Once
}

var watchSelectors = []string{"dev#", "dOut", "dIn "}

func deviceUIDs() (map[uint32]string, error) {
	ids, err := getIDs(systemObject, prop("dev#", scopeGlobal))
	if err != nil {
		return nil, err
	}

	m := make(map[uint32]string, len(ids))

	for _, id := range ids {
		if uid, err := getString(id, prop("uid ", scopeGlobal)); err == nil {
			m[id] = uid
		}
	}

	return m, nil
}

// WatchDevices reports device changes; events are dropped while C is full.
func WatchDevices() (*DeviceWatcher, error) {
	if err := loaded(); err != nil {
		return nil, err
	}

	known, err := deviceUIDs()
	if err != nil {
		return nil, err
	}

	n := notifications()
	w := &DeviceWatcher{c: make(chan DeviceEvent, 32), known: known}
	w.C = w.c

	for _, flow := range []Flow{Render, Capture} {
		if d, err := DefaultDevice(flow); err == nil {
			w.defaults[flow] = d.ID
		}
	}

	for i, s := range watchSelectors {
		if err := n.listen(systemObject, prop(s, scopeGlobal)); err != nil {
			for _, p := range watchSelectors[:i] {
				n.unlisten(systemObject, prop(p, scopeGlobal))
			}

			return nil, err
		}
	}

	w.sub = n.subscribe(w.event)

	return w, nil
}

func (w *DeviceWatcher) send(e DeviceEvent) {
	select {
	case w.c <- e:
	default:
	}
}

func (w *DeviceWatcher) event(e rawEvent) {
	if e == resync {
		for _, s := range watchSelectors {
			w.event(rawEvent{systemObject, fourcc(s), scopeGlobal, 0})
		}

		return
	}

	if e.object != systemObject {
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.known == nil {
		return
	}

	switch e.selector {
	case fourcc("dev#"):
		now, err := deviceUIDs()
		if err != nil {
			return
		}

		var removed, added []string

		for id, uid := range w.known {
			if _, ok := now[id]; !ok {
				removed = append(removed, uid)
			}
		}

		for id, uid := range now {
			if _, ok := w.known[id]; !ok {
				added = append(added, uid)
			}
		}

		slices.Sort(removed)
		slices.Sort(added)

		for _, uid := range removed {
			w.send(DeviceEvent{Kind: DeviceRemoved, ID: uid})
		}

		for _, uid := range added {
			w.send(DeviceEvent{Kind: DeviceAdded, ID: uid})
		}

		w.known = now
	case fourcc("dOut"), fourcc("dIn "):
		flow := Render
		if e.selector == fourcc("dIn ") {
			flow = Capture
		}

		ev := DeviceEvent{Kind: DefaultDeviceChanged, Flow: flow}
		if id, err := getU32(systemObject, prop(defaultSelector(flow), scopeGlobal)); err == nil && id != 0 {
			ev.ID, _ = getString(id, prop("uid ", scopeGlobal))
		}

		if w.defaults[flow] == ev.ID {
			return
		}

		w.defaults[flow] = ev.ID
		w.send(ev)
	}
}

// Close stops the notifications and closes C.
func (w *DeviceWatcher) Close() error {
	w.once.Do(func() {
		n := notifications()
		n.unsubscribe(w.sub)

		for _, s := range watchSelectors {
			n.unlisten(systemObject, prop(s, scopeGlobal))
		}

		w.mu.Lock()
		w.known = nil
		close(w.c)
		w.mu.Unlock()
	})

	return nil
}
