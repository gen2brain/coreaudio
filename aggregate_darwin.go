//go:build darwin

package coreaudio

import "unsafe"

type aggregateConfig struct {
	uid, name  string
	subdevices []string
	taps       []string
	main       string
	private    bool
	autoStart  bool
}

func createAggregate(c aggregateConfig) (uint32, error) {
	cfInit()

	var keys, values, owned []uintptr

	add := func(k string, v uintptr) {
		ks := cfString(k)
		keys = append(keys, ks)
		values = append(values, v)
		owned = append(owned, ks)
	}

	str := func(s string) uintptr {
		r := cfString(s)
		owned = append(owned, r)

		return r
	}

	flag := func(b bool) uintptr {
		var v int64
		if b {
			v = 1
		}

		r := cfNumber(v)
		owned = append(owned, r)

		return r
	}

	list := func(uids []string) uintptr {
		var items []uintptr

		for _, u := range uids {
			d := cfDictionary([]uintptr{str("uid"), str("drift")}, []uintptr{str(u), flag(false)})
			owned = append(owned, d)
			items = append(items, d)
		}

		a := cfArray(items)
		owned = append(owned, a)

		return a
	}

	add("uid", str(c.uid))
	add("name", str(c.name))
	add("private", flag(c.private))
	add("subdevices", list(c.subdevices))

	if c.main != "" {
		add("master", str(c.main))
	}

	if len(c.taps) > 0 {
		add("taps", list(c.taps))
		add("tapautostart", flag(c.autoStart))
	}

	dict := cfDictionary(keys, values)
	defer cfRelease(dict)

	defer func() {
		for _, r := range owned {
			cfRelease(r)
		}
	}()

	var (
		id  uint32
		err error
	)

	blocked(func() { err = status(fnAudioHardwareCreateAggregateDevice, dict, uintptr(unsafe.Pointer(&id))) })

	return id, err
}

func destroyAggregate(id uint32) error {
	return status(fnAudioHardwareDestroyAggregateDevice, uintptr(id))
}
