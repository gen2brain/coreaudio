//go:build darwin

package coreaudio

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

const (
	eventSlots   = 256
	wildcard     = 0xFFFFFFFF
	waitForever  = ^uintptr(0)
	scopeAnyCode = "****"
)

type rawEvent struct {
	object, selector, scope, element uint32
}

type eventRing struct {
	lock    uint32
	_       uint32
	write   uint64
	read    uint64
	dropped uint64
	sem     uintptr
	slots   [eventSlots]rawEvent
}

func listenerProc() uintptr

type listenKey struct {
	object uint32
	addr   address
}

type notifier struct {
	ring   *eventRing
	pinner runtime.Pinner

	mu     sync.Mutex
	refs   map[listenKey]int
	subs   map[int]func(rawEvent)
	nextID int
}

var (
	notifyOnce sync.Once
	notify     notifier
)

func notifications() *notifier {
	notifyOnce.Do(func() {
		n := &notify
		n.ring = new(eventRing)
		n.pinner.Pin(n.ring)
		n.ring.sem = call(fndispatch_semaphore_create, 0)
		n.refs = map[listenKey]int{}
		n.subs = map[int]func(rawEvent){}

		go n.loop()
	})

	return &notify
}

var resync = rawEvent{wildcard, wildcard, wildcard, wildcard}

func (n *notifier) loop() {
	var dropped uint64

	for {
		call(fndispatch_semaphore_wait, n.ring.sem, waitForever)

		if d := atomic.LoadUint64(&n.ring.dropped); d != dropped {
			dropped = d
			n.dispatch(resync)
		}

		for {
			r := atomic.LoadUint64(&n.ring.read)
			if r == atomic.LoadUint64(&n.ring.write) {
				break
			}

			e := n.ring.slots[r%eventSlots]
			atomic.StoreUint64(&n.ring.read, r+1)

			n.dispatch(e)
		}
	}
}

func (n *notifier) dispatch(e rawEvent) {
	n.mu.Lock()
	subs := make([]func(rawEvent), 0, len(n.subs))
	for _, f := range n.subs {
		subs = append(subs, f)
	}
	n.mu.Unlock()

	for _, f := range subs {
		f(e)
	}
}

func (n *notifier) listen(obj uint32, a address) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	k := listenKey{obj, a}
	if n.refs[k] == 0 {
		var err error

		proc := listenerProc()
		blocked(func() {
			err = status(fnAudioObjectAddPropertyListener, uintptr(obj), uintptr(unsafe.Pointer(&a)), proc, uintptr(unsafe.Pointer(n.ring)))
		})

		if err != nil {
			return err
		}
	}

	n.refs[k]++

	return nil
}

func (n *notifier) unlisten(obj uint32, a address) {
	n.mu.Lock()
	defer n.mu.Unlock()

	k := listenKey{obj, a}
	if n.refs[k]--; n.refs[k] > 0 {
		return
	}

	delete(n.refs, k)
	proc := listenerProc()
	_ = status(fnAudioObjectRemovePropertyListener, uintptr(obj), uintptr(unsafe.Pointer(&a)), proc, uintptr(unsafe.Pointer(n.ring)))
}

func (n *notifier) subscribe(f func(rawEvent)) int {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.nextID++
	n.subs[n.nextID] = f

	return n.nextID
}

func (n *notifier) unsubscribe(id int) {
	n.mu.Lock()
	delete(n.subs, id)
	n.mu.Unlock()
}

func anyAddress(selector string) address {
	return address{fourcc(selector), fourcc(scopeAnyCode), wildcard}
}
