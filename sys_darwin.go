//go:build darwin

package coreaudio

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"
)

//go:linkname syscall6 syscall.syscall6
func syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2, err uintptr)

//go:linkname syscall9 syscall.syscall9
func syscall9(fn, a1, a2, a3, a4, a5, a6, a7, a8, a9 uintptr) (r1, r2, err uintptr)

//go:nosplit
func call(fn uintptr, args ...uintptr) uintptr {
	var a [9]uintptr
	for i, v := range args {
		a[i] = v
	}

	var r uintptr
	if len(args) <= 6 {
		r, _, _ = syscall6(fn, a[0], a[1], a[2], a[3], a[4], a[5])
	} else {
		r, _, _ = syscall9(fn, a[0], a[1], a[2], a[3], a[4], a[5], a[6], a[7], a[8])
	}

	return r
}

//go:nosplit
func status(fn uintptr, args ...uintptr) error {
	return check(int32(call(fn, args...)))
}

func boolean(r uintptr) bool { return r&0xFF != 0 }

func keep(v ...any) { runtime.KeepAlive(v) }

const (
	sigBlock   = 1
	sigSetmask = 3
)

func blocked(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	all, old := uint32(0xFFFFFFFF), uint32(0)
	call(fnpthread_sigmask, sigBlock, uintptr(unsafe.Pointer(&all)), uintptr(unsafe.Pointer(&old)))

	defer func() { call(fnpthread_sigmask, sigSetmask, uintptr(unsafe.Pointer(&old)), 0) }()

	f()
}

const (
	rtldNow    = 0x2
	rtldGlobal = 0x8
)

type symbol struct {
	name string
	fn   *uintptr
}

type framework struct {
	path    string
	symbols []symbol
}

var (
	loadOnce sync.Once
	loadErr  error
)

func loaded() error {
	loadOnce.Do(func() { blocked(load) })

	return loadErr
}

func load() {
	for _, f := range frameworks {
		path := cString(f.path)
		h := call(fndlopen, uintptr(unsafe.Pointer(&path[0])), rtldNow|rtldGlobal)
		keep(path)

		if h == 0 {
			loadErr = fmt.Errorf("%w: cannot load %s", ErrNotSupported, f.path)

			return
		}

		for _, s := range f.symbols {
			name := cString(s.name)
			*s.fn = call(fndlsym, h, uintptr(unsafe.Pointer(&name[0])))
			keep(name)

			if *s.fn == 0 {
				loadErr = fmt.Errorf("%w: no %s in %s", ErrNotSupported, s.name, f.path)

				return
			}
		}
	}
}

var halOnce sync.Once

func halInit() {
	halOnce.Do(func() {
		if loaded() != nil {
			return
		}

		blocked(func() {
			var n uint32
			a := address{fourcc("dev#"), scopeGlobal, 0}
			call(fnAudioObjectGetPropertyDataSize, systemObject, uintptr(unsafe.Pointer(&a)), 0, 0, uintptr(unsafe.Pointer(&n)))
		})
	})
}
