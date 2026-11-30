//go:build darwin

package coreaudio

import (
	"strconv"
	"testing"
	"unsafe"
)

func TestCallLayer(t *testing.T) {
	for _, fn := range []uintptr{fnAudioObjectGetPropertyData, fnAudioComponentFindNext, fnCFRelease, fndispatch_semaphore_create, fnobjc_msgSend} {
		if fn == 0 {
			t.Fatal("unresolved function")
		}
	}

	if pid := call(fngetpid); int(pid) <= 0 {
		t.Fatalf("getpid %d", pid)
	}

	for _, s := range []string{"", "plain", "UTF-8 éè 日本"} {
		if got := takeString(cfString(s)); got != s {
			t.Errorf("CFString round trip %q -> %q", s, got)
		}
	}

	cfInit()

	if cfCallbacks.array == 0 || cfCallbacks.dictKey == 0 || cfCallbacks.dictValue == 0 {
		t.Fatalf("CF symbols %+v", cfCallbacks)
	}

	arr := cfArray([]uintptr{cfNumber(1), cfNumber(2)})
	if n := call(fnCFArrayGetCount, arr); n != 2 {
		t.Errorf("CFArray count %d", n)
	}

	cfRelease(arr)

	if OSStatus(fourcc("who?")).Error() != "coreaudio: 'who?'" || OSStatus(-10879).Error() != "coreaudio: invalid property" {
		t.Errorf("status names %v %v", OSStatus(fourcc("who?")), OSStatus(-10879))
	}

	ids, err := getIDs(systemObject, prop("dev#", scopeGlobal))
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range ids {
		name, err := getString(id, prop("lnam", scopeGlobal))
		if err != nil {
			t.Fatal(err)
		}

		rate, err := getF64(id, prop("nsrt", scopeGlobal))
		if err != nil {
			t.Fatal(err)
		}

		t.Logf("device %d %q %v Hz", id, name, rate)
	}

	if _, err := getU32(systemObject, prop("zzzz", scopeGlobal)); err == nil {
		t.Error("unknown property succeeded")
	} else {
		t.Logf("unknown property: %v", err)
	}

	var v uint32
	if _, err := getProperty(999999, prop("lnam", scopeGlobal), unsafe.Pointer(&v), 4); err == nil {
		t.Error("bad object succeeded")
	}
}

//go:noinline
func atDepth(n int, f func()) {
	var pad [8]uint64
	if n == 0 {
		f()

		return
	}

	pad[n%8] = uint64(n)
	atDepth(n-1, f)

	if pad[0] == 1<<63 {
		panic("unreachable")
	}
}

func TestFreshStacks(t *testing.T) {
	want, err := DefaultDevice(Render)
	if err != nil {
		t.Skipf("no output device: %v", err)
	}

	bad := make(chan string, 400)
	done := make(chan struct{})

	for depth := range 400 {
		go func() {
			defer func() { done <- struct{}{} }()

			atDepth(depth, func() {
				d, err := DefaultDevice(Render)
				if err != nil || d.ID != want.ID || d.Name != want.Name || d.Channels != want.Channels {
					bad <- strconv.Itoa(depth) + ": " + d.ID + "/" + d.Name
				}
			})
		}()
	}

	for range 400 {
		<-done
	}

	close(bad)

	n := 0
	for b := range bad {
		if n++; n <= 3 {
			t.Errorf("fresh goroutine at depth %s", b)
		}
	}

	if n > 0 {
		t.Errorf("%d of 400 reads wrong", n)
	}
}
