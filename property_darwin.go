//go:build darwin

package coreaudio

import "unsafe"

const systemObject = 1

func fourcc(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

var (
	scopeGlobal = fourcc("glob")
	scopeInput  = fourcc("inpt")
	scopeOutput = fourcc("outp")
)

type address struct {
	selector, scope, element uint32
}

func prop(selector string, scope uint32) address {
	return address{fourcc(selector), scope, 0}
}

func hasProperty(obj uint32, a address) bool {
	halInit()

	r := call(fnAudioObjectHasProperty, uintptr(obj), uintptr(unsafe.Pointer(&a)))

	return boolean(r)
}

func settable(obj uint32, a address) bool {
	halInit()

	var b uint8
	if status(fnAudioObjectIsPropertySettable, uintptr(obj), uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&b))) != nil {
		return false
	}

	return b != 0
}

func propertySize(obj uint32, a address) (uint32, error) {
	halInit()

	var n uint32
	err := status(fnAudioObjectGetPropertyDataSize, uintptr(obj), uintptr(unsafe.Pointer(&a)), 0, 0, uintptr(unsafe.Pointer(&n)))

	return n, err
}

func getProperty(obj uint32, a address, p unsafe.Pointer, size uint32) (uint32, error) {
	halInit()

	err := status(fnAudioObjectGetPropertyData, uintptr(obj), uintptr(unsafe.Pointer(&a)), 0, 0, uintptr(unsafe.Pointer(&size)), uintptr(p))
	keep(p)

	return size, err
}

func setProperty(obj uint32, a address, p unsafe.Pointer, size uint32) error {
	halInit()

	err := status(fnAudioObjectSetPropertyData, uintptr(obj), uintptr(unsafe.Pointer(&a)), 0, 0, uintptr(size), uintptr(p))
	keep(p)

	return err
}

func getU32(obj uint32, a address) (uint32, error) {
	var v uint32
	_, err := getProperty(obj, a, unsafe.Pointer(&v), 4)

	return v, err
}

func setU32(obj uint32, a address, v uint32) error {
	return setProperty(obj, a, unsafe.Pointer(&v), 4)
}

func getF32(obj uint32, a address) (float32, error) {
	var v float32
	_, err := getProperty(obj, a, unsafe.Pointer(&v), 4)

	return v, err
}

func setF32(obj uint32, a address, v float32) error {
	return setProperty(obj, a, unsafe.Pointer(&v), 4)
}

func getF64(obj uint32, a address) (float64, error) {
	var v float64
	_, err := getProperty(obj, a, unsafe.Pointer(&v), 8)

	return v, err
}

func setF64(obj uint32, a address, v float64) error {
	return setProperty(obj, a, unsafe.Pointer(&v), 8)
}

func getString(obj uint32, a address) (string, error) {
	var ref uintptr
	if _, err := getProperty(obj, a, unsafe.Pointer(&ref), uint32(unsafe.Sizeof(ref))); err != nil {
		return "", err
	}

	return takeString(ref), nil
}

func getBytes(obj uint32, a address) ([]byte, error) {
	var err error

	for range 8 {
		var n uint32

		n, err = propertySize(obj, a)
		if err != nil || n == 0 {
			return nil, err
		}

		b := make([]byte, n+64)

		var got uint32

		got, err = getProperty(obj, a, unsafe.Pointer(&b[0]), uint32(len(b)))
		if err == nil {
			return b[:got], nil
		}

		if err != OSStatus(fourcc("!siz")) {
			return nil, err
		}
	}

	return nil, err
}

func getIDs(obj uint32, a address) ([]uint32, error) {
	b, err := getBytes(obj, a)
	if err != nil {
		return nil, err
	}

	ids := make([]uint32, len(b)/4)
	for i := range ids {
		ids[i] = *(*uint32)(unsafe.Pointer(&b[4*i]))
	}

	return ids, nil
}
