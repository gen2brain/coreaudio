//go:build darwin

package coreaudio

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

// Permission is the state of the user's consent to record audio.
type Permission int

// Permission states.
const (
	PermissionUndetermined Permission = iota
	PermissionRestricted
	PermissionDenied
	PermissionGranted
)

// String returns the state name.
func (p Permission) String() string {
	switch p {
	case PermissionRestricted:
		return "restricted"
	case PermissionDenied:
		return "denied"
	case PermissionGranted:
		return "granted"
	}

	return "undetermined"
}

type avFoundation struct {
	class, mediaType, status, request uintptr
}

var (
	avOnce sync.Once
	av     avFoundation
)

func cString(s string) []byte { return append([]byte(s), 0) }

func objcClass(name string) uintptr {
	b := cString(name)
	r := call(fnobjc_getClass, uintptr(unsafe.Pointer(&b[0])))
	keep(b)

	return r
}

func selector(name string) uintptr {
	b := cString(name)
	r := call(fnsel_registerName, uintptr(unsafe.Pointer(&b[0])))
	keep(b)

	return r
}

func loadAVFoundation() (avFoundation, error) {
	avOnce.Do(func() { blocked(loadAV) })

	if av.class == 0 || av.mediaType == 0 {
		return av, ErrNotSupported
	}

	return av, nil
}

func loadAV() {
	path := cString("/System/Library/Frameworks/AVFoundation.framework/AVFoundation")

	h := call(fndlopen, uintptr(unsafe.Pointer(&path[0])), 1)
	keep(path)

	if h == 0 {
		return
	}

	name := cString("AVMediaTypeAudio")

	sym := call(fndlsym, h, uintptr(unsafe.Pointer(&name[0])))
	keep(name)

	if sym == 0 {
		return
	}

	av = avFoundation{
		class:     objcClass("AVCaptureDevice"),
		mediaType: *(*uintptr)(unsafe.Add(nil, sym)),
		status:    selector("authorizationStatusForMediaType:"),
		request:   selector("requestAccessForMediaType:completionHandler:"),
	}
}

// CapturePermission reports whether the user allowed this process to record audio.
func CapturePermission() (Permission, error) {
	if err := loaded(); err != nil {
		return PermissionUndetermined, err
	}

	a, err := loadAVFoundation()
	if err != nil {
		return PermissionUndetermined, err
	}

	var p Permission

	blocked(func() { p = Permission(call(fnobjc_msgSend, a.class, a.status, a.mediaType)) })

	return p, nil
}

type blockDescriptor struct {
	reserved, size uint64
}

type permissionBlock struct {
	isa        uintptr
	flags      int32
	reserved   int32
	invoke     uintptr
	descriptor *blockDescriptor
	answer     uint32
	_          uint32
	sem        uintptr
}

const blockIsGlobal = 1 << 28

func grantedProc() uintptr

var (
	requestMu  sync.Mutex
	blockDesc  = blockDescriptor{size: uint64(unsafe.Sizeof(permissionBlock{}))}
	grantBlock permissionBlock
)

func hasUsageDescription() bool {
	bundle := call(fnCFBundleGetMainBundle)
	if bundle == 0 {
		return false
	}

	key := cfString("NSMicrophoneUsageDescription")
	defer cfRelease(key)

	return call(fnCFBundleGetValueForInfoDictionaryKey, bundle, key) != 0
}

// RequestCapturePermission asks the user to allow recording; the app needs NSMicrophoneUsageDescription.
func RequestCapturePermission() (Permission, error) {
	p, err := CapturePermission()
	if err != nil || p != PermissionUndetermined {
		return p, err
	}

	if !hasUsageDescription() {
		return p, ErrNotSupported
	}

	requestMu.Lock()
	defer requestMu.Unlock()

	a, _ := loadAVFoundation()

	b := &grantBlock
	if b.isa == 0 {
		b.isa = cfSymbol("_NSConcreteGlobalBlock")
		b.flags = blockIsGlobal
		b.invoke = grantedProc()
		b.descriptor = &blockDesc
		b.sem = call(fndispatch_semaphore_create, 0)
	}

	if b.isa == 0 || b.sem == 0 {
		return p, ErrNotSupported
	}

	atomic.StoreUint32(&b.answer, 0)

	blocked(func() { call(fnobjc_msgSend, a.class, a.request, a.mediaType, uintptr(unsafe.Pointer(b))) })
	call(fndispatch_semaphore_wait, b.sem, waitForever)

	if atomic.LoadUint32(&b.answer) == 2 {
		return PermissionGranted, nil
	}

	return PermissionDenied, nil
}

func checkCapturePermission() error {
	p, err := CapturePermission()
	if err != nil {
		return nil
	}

	if p == PermissionDenied || p == PermissionRestricted {
		return ErrPermission
	}

	return nil
}
