//go:build darwin

package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/gen2brain/coreaudio"
)

func main() {
	var (
		device  string
		capture bool
		volume  float64
		mute    string
		watch   bool
	)

	flag.StringVar(&device, "device", "", "Device UID (default: the default device)")
	flag.BoolVar(&capture, "capture", false, "Use the input side of the device")
	flag.Float64Var(&volume, "volume", -1, "Set the main volume, 0 to 1")
	flag.StringVar(&mute, "mute", "", "Set mute: on or off")
	flag.BoolVar(&watch, "watch", false, "Print volume changes until interrupted")
	flag.Parse()

	flow := coreaudio.Render
	if capture {
		flow = coreaudio.Capture
	}

	m, err := coreaudio.OpenMixer(device, flow)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer m.Close()

	if volume >= 0 {
		if err := m.SetVolume(float32(volume)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	if mute == "on" || mute == "off" {
		if err := m.SetMute(mute == "on"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	v, _ := m.Volume()
	db, _ := m.VolumeDB()
	muted, _ := m.Mute()
	lo, hi, _ := m.Range()
	n, _ := m.Channels()

	fmt.Printf("%s: volume %.0f%% (%.2f dB, range %.2f..%.2f), muted %v, %d channels\n", m.Device().Name, v*100, db, lo, hi, muted, n)

	for i := range n {
		if c, err := m.ChannelVolume(i); err == nil {
			fmt.Printf("  channel %d: %.0f%%\n", i, c*100)
		}
	}

	if !watch {
		return
	}

	events, err := m.Watch()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)

	for {
		select {
		case e := <-events:
			fmt.Printf("volume %.0f%%, muted %v\n", e.Volume*100, e.Mute)
		case <-stop:
			return
		}
	}
}
