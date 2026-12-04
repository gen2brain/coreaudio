//go:build darwin

package coreaudio

import (
	"math/bits"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

const (
	auScopeGlobal = 0
	auScopeInput  = 1
	auScopeOutput = 2

	auStreamFormat          = 8
	auMaximumFramesPerSlice = 14
	auSetRenderCallback     = 23
	auCurrentDevice         = 2000
	auEnableIO              = 2003
	auSetInputCallback      = 2005

	maxSliceFrames = 4096
	waitSlice      = 50 * time.Millisecond
)

type audioBufferList struct {
	count    uint32
	_        uint32
	channels uint32
	size     uint32
	data     uintptr
}

type rtState struct {
	buf        uintptr
	mask       uint64
	write      uint64
	read       uint64
	sem        uintptr
	xruns      uint64
	frames     uint64
	thread     uintptr
	frameSize  uint64
	unit       uintptr
	status     int64
	scratch    uintptr
	scratchLen uint64
	abl        audioBufferList
	counting   uint32
}

func renderProc() uintptr
func inputProc() uintptr

// Stream is an open playback or capture stream.
type Stream struct {
	flow Flow
	dev  Device
	cfg  Config
	unit uintptr

	rt      *rtState
	ring    []byte
	scratch []byte
	pinner  runtime.Pinner

	io  sync.Mutex
	tap *tap

	invalid  atomic.Bool
	discard  atomic.Bool
	sub      int
	watched  bool
	explicit bool

	mu      sync.Mutex
	started bool
	closed  atomic.Bool
}

type callbackStruct struct {
	proc, refCon uintptr
}

func newUnit(subtype string) (uintptr, error) {
	desc := [5]uint32{fourcc("auou"), fourcc(subtype), fourcc("appl"), 0, 0}

	var comp uintptr

	blocked(func() { comp = call(fnAudioComponentFindNext, 0, uintptr(unsafe.Pointer(&desc))) })

	if comp == 0 {
		return 0, ErrNotSupported
	}

	var (
		unit uintptr
		err  error
	)

	blocked(func() { err = status(fnAudioComponentInstanceNew, comp, uintptr(unsafe.Pointer(&unit))) })

	if err != nil {
		return 0, err
	}

	return unit, nil
}

func setUnitProperty(unit uintptr, id, scope, element uint32, p unsafe.Pointer, size uintptr) error {
	err := status(fnAudioUnitSetProperty, unit, uintptr(id), uintptr(scope), uintptr(element), uintptr(p), size)
	keep(p)

	return err
}

func getUnitProperty(unit uintptr, id, scope, element uint32, p unsafe.Pointer, size uint32) error {
	err := status(fnAudioUnitGetProperty, unit, uintptr(id), uintptr(scope), uintptr(element), uintptr(p), uintptr(unsafe.Pointer(&size)))
	keep(p)

	return err
}

func newStream(flow Flow, d Device, c Config) *Stream {
	s := &Stream{flow: flow, dev: d, cfg: c}

	size := int(int64(c.Rate) * int64(c.FrameSize()) * int64(c.Buffer) / int64(time.Second))

	if flow == Capture {
		size = max(size, 2*maxSliceFrames*c.FrameSize())
	} else {
		io := uint32(maxSliceFrames)
		if v, err := getU32(d.object, prop("fsiz", scopeGlobal)); err == nil && v > 0 {
			io = v
		}

		frames := int(io)
		if d.Rate > 0 {
			frames = int(float64(io) * float64(c.Rate) / d.Rate)
		}

		size = max(size, frames*c.FrameSize())
	}

	size = 1 << bits.Len(uint(size-1))

	s.ring = make([]byte, size)
	s.rt = &rtState{
		buf:       uintptr(unsafe.Pointer(&s.ring[0])),
		mask:      uint64(size - 1),
		frameSize: uint64(c.FrameSize()),
		sem:       call(fndispatch_semaphore_create, 0),
	}

	s.pinner.Pin(s.rt)
	s.pinner.Pin(&s.ring[0])

	openStreams.Lock()
	openStreams.m[s] = struct{}{}
	openStreams.Unlock()

	return s
}

var openStreams = struct {
	sync.Mutex
	m map[*Stream]struct{}
}{m: map[*Stream]struct{}{}}

// OpenPlayback opens a render stream, on the default device when id is empty.
func OpenPlayback(id string, c Config) (*Stream, error) {
	if err := loaded(); err != nil {
		return nil, err
	}

	d, err := lookup(id, Render)
	if err != nil {
		return nil, err
	}

	if c, err = c.withDefaults(d); err != nil {
		return nil, err
	}

	subtype := "ahal"
	if id == "" {
		subtype = "def "
	}

	unit, err := newUnit(subtype)
	if err != nil {
		return nil, err
	}

	s := newStream(Render, d, c)
	s.unit = unit
	s.explicit = id != ""

	if err := s.setupPlayback(id != ""); err != nil {
		s.release()

		return nil, err
	}

	if id != "" {
		if err := s.watch(); err != nil {
			s.release()

			return nil, err
		}
	}

	return s, nil
}

func (s *Stream) setupPlayback(explicit bool) error {
	if explicit {
		obj := s.dev.object
		if err := setUnitProperty(s.unit, auCurrentDevice, auScopeGlobal, 0, unsafe.Pointer(&obj), 4); err != nil {
			return err
		}
	}

	desc := s.cfg.description()
	if err := setUnitProperty(s.unit, auStreamFormat, auScopeInput, 0, unsafe.Pointer(&desc), unsafe.Sizeof(desc)); err != nil {
		return formatError(err)
	}

	cb := callbackStruct{renderProc(), uintptr(unsafe.Pointer(s.rt))}
	if err := setUnitProperty(s.unit, auSetRenderCallback, auScopeInput, 0, unsafe.Pointer(&cb), unsafe.Sizeof(cb)); err != nil {
		return err
	}

	return s.initialize()
}

// OpenCapture opens a capture stream, on the default device when id is empty.
func OpenCapture(id string, c Config) (*Stream, error) {
	if err := loaded(); err != nil {
		return nil, err
	}

	d, err := lookup(id, Capture)
	if err != nil {
		return nil, err
	}

	if err := checkCapturePermission(); err != nil {
		return nil, err
	}

	return openInput(d, c)
}

func openInput(d Device, c Config) (*Stream, error) {
	c, err := c.withDefaults(d)
	if err != nil {
		return nil, err
	}

	if float64(c.Rate) != d.Rate {
		return nil, ErrUnsupportedFormat
	}

	unit, err := newUnit("ahal")
	if err != nil {
		return nil, err
	}

	s := newStream(Capture, d, c)
	s.unit = unit

	if err := s.setupCapture(); err != nil {
		s.release()

		return nil, err
	}

	if err := s.watch(); err != nil {
		s.release()

		return nil, err
	}

	return s, nil
}

func (s *Stream) setupCapture() error {
	on, off := uint32(1), uint32(0)

	if err := setUnitProperty(s.unit, auEnableIO, auScopeInput, 1, unsafe.Pointer(&on), 4); err != nil {
		return err
	}

	if err := setUnitProperty(s.unit, auEnableIO, auScopeOutput, 0, unsafe.Pointer(&off), 4); err != nil {
		return err
	}

	obj := s.dev.object
	if err := setUnitProperty(s.unit, auCurrentDevice, auScopeGlobal, 0, unsafe.Pointer(&obj), 4); err != nil {
		return err
	}

	desc := s.cfg.description()
	if err := setUnitProperty(s.unit, auStreamFormat, auScopeOutput, 1, unsafe.Pointer(&desc), unsafe.Sizeof(desc)); err != nil {
		return formatError(err)
	}

	slice := uint32(maxSliceFrames)
	if err := setUnitProperty(s.unit, auMaximumFramesPerSlice, auScopeGlobal, 0, unsafe.Pointer(&slice), 4); err != nil {
		return err
	}

	if err := getUnitProperty(s.unit, auMaximumFramesPerSlice, auScopeGlobal, 0, unsafe.Pointer(&slice), 4); err != nil {
		return err
	}

	s.scratch = make([]byte, int(slice)*s.cfg.FrameSize())
	s.pinner.Pin(&s.scratch[0])
	s.rt.scratch = uintptr(unsafe.Pointer(&s.scratch[0]))
	s.rt.scratchLen = uint64(len(s.scratch))
	s.rt.unit = s.unit
	s.rt.abl = audioBufferList{count: 1, channels: uint32(s.cfg.Channels)}

	cb := callbackStruct{inputProc(), uintptr(unsafe.Pointer(s.rt))}
	if err := setUnitProperty(s.unit, auSetInputCallback, auScopeGlobal, 0, unsafe.Pointer(&cb), unsafe.Sizeof(cb)); err != nil {
		return err
	}

	return s.initialize()
}

func (s *Stream) initialize() error {
	var err error

	blocked(func() { err = status(fnAudioUnitInitialize, s.unit) })

	return err
}

func formatError(err error) error {
	if s, ok := err.(OSStatus); ok && (s == -10868 || s == OSStatus(fourcc("fmt?")) || s == -50) {
		return ErrUnsupportedFormat
	}

	return err
}

func (s *Stream) release() {
	if s.unit != 0 {
		call(fnAudioUnitUninitialize, s.unit)
		call(fnAudioComponentInstanceDispose, s.unit)
		s.unit = 0
	}

	if s.rt.sem != 0 {
		call(fndispatch_release, s.rt.sem)
		s.rt.sem = 0
	}

	s.pinner.Unpin()

	openStreams.Lock()
	delete(openStreams.m, s)
	openStreams.Unlock()

	if s.tap != nil {
		s.tap.close()
		s.tap = nil
	}
}

// Config is the stream's format and buffer duration.
func (s *Stream) Config() Config { return s.cfg }

// Device is the device the stream was opened on.
func (s *Stream) Device() Device { return s.dev }

func (s *Stream) wait() {
	call(fndispatch_semaphore_wait, s.rt.sem, call(fndispatch_time, 0, uintptr(waitSlice)))
}

func (s *Stream) check() error {
	if s.closed.Load() {
		return ErrClosed
	}

	if s.invalid.Load() {
		return ErrDeviceInvalidated
	}

	if st := atomic.SwapInt64(&s.rt.status, 0); st != 0 {
		return OSStatus(st)
	}

	return nil
}

func (s *Stream) watch() error {
	n := notifications()

	if err := n.listen(systemObject, prop("dev#", scopeGlobal)); err != nil {
		return err
	}

	if err := n.listen(s.dev.object, prop("livn", scopeGlobal)); err != nil {
		n.unlisten(systemObject, prop("dev#", scopeGlobal))

		return err
	}

	s.sub = n.subscribe(s.deviceEvent)
	s.watched = true

	return nil
}

func (s *Stream) unwatch() {
	if !s.watched {
		return
	}

	n := notifications()
	n.unsubscribe(s.sub)
	n.unlisten(s.dev.object, prop("livn", scopeGlobal))
	n.unlisten(systemObject, prop("dev#", scopeGlobal))
	s.watched = false
}

func (s *Stream) deviceEvent(e rawEvent) {
	switch {
	case e == resync:
	case e.object == systemObject && e.selector == fourcc("dev#"):
	case e.object == s.dev.object && e.selector == fourcc("livn"):
	default:
		return
	}

	if s.closed.Load() || s.invalid.Load() {
		return
	}

	if alive, err := getU32(s.dev.object, prop("livn", scopeGlobal)); err == nil && alive != 0 {
		return
	}

	s.invalid.Store(true)

	s.mu.Lock()
	if !s.closed.Load() {
		call(fndispatch_semaphore_signal, s.rt.sem)
	}
	s.mu.Unlock()
}

// Start starts the stream.
func (s *Stream) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.check(); err != nil {
		return err
	}

	if s.started {
		return nil
	}

	var err error

	blocked(func() { err = status(fnAudioOutputUnitStart, s.unit) })

	if err != nil {
		return err
	}

	s.started = true

	if s.flow == Render {
		atomic.StoreUint32(&s.rt.counting, 1)
	}

	return nil
}

// Stop stops the stream and discards buffered audio.
func (s *Stream) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.stop()
}

func (s *Stream) stop() error {
	if s.closed.Load() {
		return ErrClosed
	}

	atomic.StoreUint32(&s.rt.counting, 0)

	if !s.started {
		return nil
	}

	err := status(fnAudioOutputUnitStop, s.unit)
	s.started = false

	if s.flow == Render {
		atomic.StoreUint64(&s.rt.read, atomic.LoadUint64(&s.rt.write))
	} else {
		s.discard.Store(true)
	}

	return err
}

func (s *Stream) isStarted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.started
}

// Write queues interleaved frames, starting the stream once the buffer is full.
func (s *Stream) Write(p []byte) (int, error) {
	if s.flow != Render {
		return 0, ErrWrongDirection
	}

	fs := s.cfg.FrameSize()
	if len(p)%fs != 0 {
		return 0, ErrPartialFrame
	}

	s.io.Lock()
	defer s.io.Unlock()

	size := uint64(len(s.ring))
	n := 0

	for n < len(p) {
		if err := s.check(); err != nil {
			return n, err
		}

		w := atomic.LoadUint64(&s.rt.write)
		free := size - (w - atomic.LoadUint64(&s.rt.read))
		free -= free % uint64(fs)

		if free == 0 {
			if !s.isStarted() {
				if err := s.Start(); err != nil {
					return n, err
				}
			}

			s.wait()

			continue
		}

		k := min(int(free), len(p)-n)
		off := int(w & s.rt.mask)
		c := copy(s.ring[off:], p[n:n+k])
		copy(s.ring, p[n+c:n+k])
		atomic.StoreUint64(&s.rt.write, w+uint64(k))
		n += k
	}

	return n, nil
}

// Read captures interleaved frames until p is full, starting the stream.
func (s *Stream) Read(p []byte) (int, error) {
	if s.flow != Capture {
		return 0, ErrWrongDirection
	}

	fs := s.cfg.FrameSize()
	if len(p)%fs != 0 {
		return 0, ErrPartialFrame
	}

	s.io.Lock()
	defer s.io.Unlock()

	n := 0

	for n < len(p) {
		if s.discard.Swap(false) {
			atomic.StoreUint64(&s.rt.read, atomic.LoadUint64(&s.rt.write))
		}

		if !s.isStarted() {
			if err := s.Start(); err != nil {
				return n, err
			}
		}

		if err := s.check(); err != nil {
			return n, err
		}

		r := atomic.LoadUint64(&s.rt.read)
		avail := atomic.LoadUint64(&s.rt.write) - r

		if avail == 0 {
			s.wait()

			continue
		}

		k := min(int(avail), len(p)-n)
		off := int(r & s.rt.mask)
		c := copy(p[n:n+k], s.ring[off:])
		copy(p[n+c:n+k], s.ring)
		atomic.StoreUint64(&s.rt.read, r+uint64(k))
		n += k
	}

	return n, nil
}

// Buffered is the number of bytes in the stream's ring buffer.
func (s *Stream) Buffered() int {
	return int(atomic.LoadUint64(&s.rt.write) - atomic.LoadUint64(&s.rt.read))
}

// Drain waits until everything written has played and stops the stream.
func (s *Stream) Drain() error {
	if s.flow != Render {
		return ErrWrongDirection
	}

	s.io.Lock()
	defer s.io.Unlock()

	if s.Buffered() == 0 && !s.isStarted() {
		return s.check()
	}

	if err := s.Start(); err != nil {
		return err
	}

	atomic.StoreUint32(&s.rt.counting, 0)

	for s.Buffered() > 0 {
		if err := s.check(); err != nil {
			return err
		}

		s.wait()
	}

	time.Sleep(s.deviceLatency())

	return s.Stop()
}

func (s *Stream) currentDevice() (uint32, float64) {
	if s.flow != Render || s.explicit || s.closed.Load() {
		return s.dev.object, s.dev.Rate
	}

	var obj uint32
	if err := getUnitProperty(s.unit, auCurrentDevice, auScopeGlobal, 0, unsafe.Pointer(&obj), 4); err != nil || obj == 0 {
		return s.dev.object, s.dev.Rate
	}

	rate, err := getF64(obj, prop("nsrt", scopeGlobal))
	if err != nil || rate <= 0 {
		rate = s.dev.Rate
	}

	return obj, rate
}

func (s *Stream) deviceLatency() time.Duration {
	scope := s.flow.scope()
	obj, rate := s.currentDevice()

	frames := 0
	for _, sel := range []string{"ltnc", "saft"} {
		if v, err := getU32(obj, prop(sel, scope)); err == nil {
			frames += int(v)
		}
	}

	if v, err := getU32(obj, prop("fsiz", scopeGlobal)); err == nil {
		frames += int(v)
	}

	if rate <= 0 {
		return 0
	}

	return time.Duration(float64(frames) / rate * float64(time.Second))
}

// Latency is the device latency plus the audio buffered in the stream.
func (s *Stream) Latency() (time.Duration, error) {
	if err := s.check(); err != nil {
		return 0, err
	}

	buffered := time.Duration(s.Buffered()/s.cfg.FrameSize()) * time.Second / time.Duration(s.cfg.Rate)

	return s.deviceLatency() + buffered, nil
}

// Position is the number of frames the device has rendered or captured.
func (s *Stream) Position() uint64 { return atomic.LoadUint64(&s.rt.frames) }

// Xruns counts underflows of a playback stream or dropped captures of a capture stream.
func (s *Stream) Xruns() int { return int(atomic.LoadUint64(&s.rt.xruns)) }

// Close stops the stream and releases it; a blocked Write or Read returns ErrClosed.
func (s *Stream) Close() error {
	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()

		return nil
	}

	if s.started {
		call(fnAudioOutputUnitStop, s.unit)
		s.started = false
	}

	s.closed.Store(true)
	s.mu.Unlock()

	s.unwatch()
	call(fndispatch_semaphore_signal, s.rt.sem)

	s.io.Lock()
	s.release()
	s.io.Unlock()

	return nil
}
