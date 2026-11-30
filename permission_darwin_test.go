//go:build darwin

package coreaudio

import (
	"testing"
	"unsafe"
)

func TestGrantedBlock(t *testing.T) {
	for _, granted := range []uintptr{0, 1} {
		b := &permissionBlock{sem: call(fndispatch_semaphore_create, 0), descriptor: &blockDesc}

		call(grantedProc(), uintptr(unsafe.Pointer(b)), granted)

		if r := call(fndispatch_semaphore_wait, b.sem, 0); r != 0 {
			t.Errorf("granted %d: semaphore not signalled", granted)
		}

		if b.answer != uint32(granted+1) {
			t.Errorf("granted %d: answer %d", granted, b.answer)
		}

		call(fndispatch_release, b.sem)
	}

	p, err := CapturePermission()
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("capture permission %s", p)

	if _, err := RequestCapturePermission(); p == PermissionUndetermined && err != ErrNotSupported {
		t.Errorf("request without a usage description: %v", err)
	}
}
