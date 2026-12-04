//go:build darwin

package coreaudio

import (
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

var (
	tapCount atomic.Uint64

	tapOnce                   sync.Once
	fnCreateTap, fnDestroyTap uintptr
)

func tapFunctions() bool {
	tapOnce.Do(func() {
		fnCreateTap = cfSymbol("AudioHardwareCreateProcessTap")
		fnDestroyTap = cfSymbol("AudioHardwareDestroyProcessTap")
	})

	return fnCreateTap != 0 && fnDestroyTap != 0
}

func processObject(pid int) (uint32, error) {
	q := int32(pid)
	a := prop("id2p", scopeGlobal)

	var obj uint32
	size := uint32(4)

	if err := status(fnAudioObjectGetPropertyData, systemObject, uintptr(unsafe.Pointer(&a)), 4, uintptr(unsafe.Pointer(&q)), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&obj))); err != nil {
		return 0, err
	}

	if obj == 0 {
		return 0, ErrNotFound
	}

	return obj, nil
}

func msgSend(obj uintptr, sel string, args ...uintptr) uintptr {
	a := append([]uintptr{obj, selector(sel)}, args...)

	return call(fnobjc_msgSend, a...)
}

type tap struct {
	desc      uintptr
	id        uint32
	aggregate uint32
}

func createTap(pids []int) (*tap, error) {
	if !tapFunctions() {
		return nil, ErrNotSupported
	}

	cls := objcClass("CATapDescription")
	if cls == 0 {
		return nil, ErrNotSupported
	}

	var objs []uintptr

	defer func() {
		for _, o := range objs {
			cfRelease(o)
		}
	}()

	for _, pid := range pids {
		obj, err := processObject(pid)
		if err != nil {
			return nil, err
		}

		objs = append(objs, call(fnCFNumberCreate, 0, cfNumberSInt32Type, uintptr(unsafe.Pointer(&obj))))
	}

	list := cfArray(objs)
	defer cfRelease(list)

	initializer := "initStereoGlobalTapButExcludeProcesses:"
	if len(pids) > 0 {
		initializer = "initStereoMixdownOfProcesses:"
	}

	t := &tap{desc: msgSend(msgSend(cls, "alloc"), initializer, list)}
	if t.desc == 0 {
		return nil, ErrNotSupported
	}

	msgSend(t.desc, "setPrivate:", 1)

	var err error

	blocked(func() { err = status(fnCreateTap, t.desc, uintptr(unsafe.Pointer(&t.id))) })

	if err != nil {
		t.close()

		if err == OSStatus(fourcc("!hog")) || err == OSStatus(fourcc("nope")) {
			return nil, ErrPermission
		}

		return nil, err
	}

	uid, err := getString(t.id, prop("tuid", scopeGlobal))
	if err != nil {
		t.close()

		return nil, err
	}

	out, err := DefaultDevice(Render)
	if err != nil {
		t.close()

		return nil, err
	}

	n := tapCount.Add(1)
	agg := "coreaudio-loopback-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatUint(n, 10) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)

	t.aggregate, err = createAggregate(aggregateConfig{
		uid: agg, name: "coreaudio loopback", main: out.ID, subdevices: []string{out.ID},
		taps: []string{uid}, private: true, autoStart: true,
	})
	if err != nil {
		t.close()

		return nil, err
	}

	return t, nil
}

func (t *tap) format() (streamDescription, error) {
	var d streamDescription
	_, err := getProperty(t.id, prop("tfmt", scopeGlobal), unsafe.Pointer(&d), uint32(unsafe.Sizeof(d)))

	return d, err
}

func (t *tap) close() {
	if t.aggregate != 0 {
		_ = destroyAggregate(t.aggregate)
		t.aggregate = 0
	}

	if t.id != 0 {
		call(fnDestroyTap, uintptr(t.id))
		t.id = 0
	}

	if t.desc != 0 {
		msgSend(t.desc, "release")
		t.desc = 0
	}
}

// OpenLoopback captures what the system plays, or only the given processes; it needs macOS 14.2.
func OpenLoopback(c Config, pids ...int) (*Stream, error) {
	if err := loaded(); err != nil {
		return nil, err
	}

	t, err := createTap(pids)
	if err != nil {
		return nil, err
	}

	f, err := t.format()
	if err != nil {
		t.close()

		return nil, err
	}

	d, err := describe(t.aggregate, Capture)
	if err != nil {
		t.close()

		return nil, err
	}

	if d.Channels == 0 {
		d.Channels = int(f.channelsPerFrame)
	}

	if d.Rate == 0 {
		d.Rate = f.sampleRate
	}

	s, err := openInput(d, c)
	if err != nil {
		t.close()

		return nil, err
	}

	s.tap = t

	return s, nil
}
