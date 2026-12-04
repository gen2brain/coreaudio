//go:build darwin

package coreaudio

import (
	"sync"
	"unsafe"
)

const (
	cfStringEncodingUTF8 = 0x08000100
	cfNumberSInt32Type   = 3
	cfNumberSInt64Type   = 4
)

func cfString(s string) uintptr {
	if s == "" {
		return call(fnCFStringCreateWithBytes, 0, 0, 0, cfStringEncodingUTF8, 0)
	}

	b := []byte(s)
	r := call(fnCFStringCreateWithBytes, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), cfStringEncodingUTF8, 0)
	keep(b)

	return r
}

func goString(ref uintptr) string {
	if ref == 0 {
		return ""
	}

	n := call(fnCFStringGetMaximumSizeForEncoding, call(fnCFStringGetLength, ref), cfStringEncodingUTF8) + 1
	b := make([]byte, n)

	if !boolean(call(fnCFStringGetCString, ref, uintptr(unsafe.Pointer(&b[0])), n, cfStringEncodingUTF8)) {
		return ""
	}

	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}

	return string(b)
}

func cfRelease(ref uintptr) {
	if ref != 0 {
		call(fnCFRelease, ref)
	}
}

func takeString(ref uintptr) string {
	s := goString(ref)
	cfRelease(ref)

	return s
}

func cfNumber(v int64) uintptr {
	return call(fnCFNumberCreate, 0, cfNumberSInt64Type, uintptr(unsafe.Pointer(&v)))
}

var (
	cfOnce      sync.Once
	cfCallbacks struct {
		array, dictKey, dictValue uintptr
	}
)

func cfSymbol(name string) uintptr {
	if loaded() != nil {
		return 0
	}

	b := append([]byte(name), 0)
	r := call(fndlsym, ^uintptr(1), uintptr(unsafe.Pointer(&b[0])))
	keep(b)

	return r
}

func cfInit() {
	cfOnce.Do(func() {
		cfCallbacks.array = cfSymbol("kCFTypeArrayCallBacks")
		cfCallbacks.dictKey = cfSymbol("kCFTypeDictionaryKeyCallBacks")
		cfCallbacks.dictValue = cfSymbol("kCFTypeDictionaryValueCallBacks")
	})
}

func cfArray(values []uintptr) uintptr {
	cfInit()

	if len(values) == 0 {
		return call(fnCFArrayCreate, 0, 0, 0, cfCallbacks.array)
	}

	r := call(fnCFArrayCreate, 0, uintptr(unsafe.Pointer(&values[0])), uintptr(len(values)), cfCallbacks.array)
	keep(values)

	return r
}

func cfDictionary(keys, values []uintptr) uintptr {
	cfInit()

	if len(keys) == 0 {
		return call(fnCFDictionaryCreate, 0, 0, 0, 0, cfCallbacks.dictKey, cfCallbacks.dictValue)
	}

	r := call(fnCFDictionaryCreate, 0, uintptr(unsafe.Pointer(&keys[0])), uintptr(unsafe.Pointer(&values[0])), uintptr(len(keys)), cfCallbacks.dictKey, cfCallbacks.dictValue)
	keep(keys, values)

	return r
}
