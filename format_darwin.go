//go:build darwin

package coreaudio

import "time"

// Format is a sample format.
type Format int

// Sample formats; S24 is packed, S24In32 holds 24 bits in the high bytes of 32.
const (
	FormatUnknown Format = iota
	S16
	S24
	S24In32
	S32
	F32
)

// Bytes is the size of one sample.
func (f Format) Bytes() int {
	switch f {
	case S16:
		return 2
	case S24:
		return 3
	case S24In32, S32, F32:
		return 4
	}

	return 0
}

// String returns the format name.
func (f Format) String() string {
	switch f {
	case S16:
		return "s16"
	case S24:
		return "s24"
	case S24In32:
		return "s24in32"
	case S32:
		return "s32"
	case F32:
		return "f32"
	}

	return "unknown"
}

// Config is a stream format and buffering request.
type Config struct {
	// Rate is the sample rate in Hz; zero means the device rate.
	Rate int
	// Channels is the number of interleaved channels; zero means the device channels.
	Channels int
	// Format is the sample format; FormatUnknown means F32.
	Format Format
	// Buffer is the duration of the stream's ring buffer; zero means 100 ms.
	Buffer time.Duration
}

// FrameSize is the size of one frame in bytes.
func (c Config) FrameSize() int {
	return c.Channels * c.Format.Bytes()
}

const (
	formatLinearPCM   = 0x6C70636D
	flagFloat         = 1 << 0
	flagSignedInteger = 1 << 2
	flagPacked        = 1 << 3
	flagAlignedHigh   = 1 << 4
)

type streamDescription struct {
	sampleRate       float64
	formatID         uint32
	formatFlags      uint32
	bytesPerPacket   uint32
	framesPerPacket  uint32
	bytesPerFrame    uint32
	channelsPerFrame uint32
	bitsPerChannel   uint32
	_                uint32
}

func (c Config) description() streamDescription {
	d := streamDescription{
		sampleRate:       float64(c.Rate),
		formatID:         formatLinearPCM,
		bytesPerPacket:   uint32(c.FrameSize()),
		framesPerPacket:  1,
		bytesPerFrame:    uint32(c.FrameSize()),
		channelsPerFrame: uint32(c.Channels),
		bitsPerChannel:   uint32(8 * c.Format.Bytes()),
	}

	switch c.Format {
	case F32:
		d.formatFlags = flagFloat | flagPacked
	case S24In32:
		d.formatFlags = flagSignedInteger | flagAlignedHigh
		d.bitsPerChannel = 24
	default:
		d.formatFlags = flagSignedInteger | flagPacked
	}

	return d
}

func (c Config) withDefaults(d Device) (Config, error) {
	if c.Format == FormatUnknown {
		c.Format = F32
	}

	if c.Format.Bytes() == 0 || c.Rate < 0 || c.Channels < 0 || c.Buffer < 0 {
		return c, ErrUnsupportedFormat
	}

	if c.Rate == 0 {
		c.Rate = int(d.Rate)
	}

	if c.Channels == 0 {
		c.Channels = d.Channels
	}

	if c.Buffer == 0 {
		c.Buffer = 100 * time.Millisecond
	}

	if c.Rate < 1 || c.Rate > 1536000 || c.Channels < 1 || c.Channels > 64 {
		return c, ErrUnsupportedFormat
	}

	return c, nil
}
