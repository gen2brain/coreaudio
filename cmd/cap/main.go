//go:build darwin

package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/gen2brain/coreaudio"
)

func main() {
	var (
		device   string
		loopback bool
		pid      int
		duration time.Duration
	)

	flag.StringVar(&device, "device", "", "Device UID (default: the default input device)")
	flag.BoolVar(&loopback, "loopback", false, "Capture what the system plays")
	flag.IntVar(&pid, "pid", 0, "With -loopback, capture only this process")
	flag.DurationVar(&duration, "duration", 5*time.Second, "Capture duration")
	flag.Parse()

	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: cap [flags] out.wav")
		os.Exit(2)
	}

	c := coreaudio.Config{Format: coreaudio.S16}

	var (
		s   *coreaudio.Stream
		err error
	)

	switch {
	case loopback && pid != 0:
		s, err = coreaudio.OpenLoopback(c, pid)
	case loopback:
		s, err = coreaudio.OpenLoopback(c)
	default:
		s, err = coreaudio.OpenCapture(device, c)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer s.Close()

	c = s.Config()
	data := make([]byte, int(duration.Seconds()*float64(c.Rate))*c.FrameSize())

	if _, err := s.Read(data); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	h := make([]byte, 0, 44)
	h = append(h, "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(36+len(data)))
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 16)
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint16(h, uint16(c.Channels))
	h = binary.LittleEndian.AppendUint32(h, uint32(c.Rate))
	h = binary.LittleEndian.AppendUint32(h, uint32(c.Rate*c.FrameSize()))
	h = binary.LittleEndian.AppendUint16(h, uint16(c.FrameSize()))
	h = binary.LittleEndian.AppendUint16(h, 16)
	h = append(h, "data"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(len(data)))

	if err := os.WriteFile(flag.Arg(0), append(h, data...), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	fmt.Printf("captured %v from %s at %d Hz, %d channels, %d dropped\n", duration, s.Device().Name, c.Rate, c.Channels, s.Xruns())
}
