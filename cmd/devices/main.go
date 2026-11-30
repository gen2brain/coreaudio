//go:build darwin

package main

import (
	"fmt"
	"os"

	"github.com/gen2brain/coreaudio"
)

func main() {
	for _, flow := range []coreaudio.Flow{coreaudio.Render, coreaudio.Capture} {
		def, err := coreaudio.DefaultDevice(flow)
		if err != nil {
			fmt.Fprintf(os.Stderr, "default %s: %v\n", flow, err)
		}

		devs, err := coreaudio.Devices(flow)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", flow, err)
			os.Exit(1)
		}

		fmt.Printf("%s:\n", flow)

		for _, d := range devs {
			mark := " "
			if d.ID == def.ID {
				mark = "*"
			}

			fmt.Printf(" %s %-32s %-12s %2d ch %6.0f Hz  %s\n", mark, d.Name, d.Transport, d.Channels, d.Rate, d.ID)
		}
	}

	if p, err := coreaudio.CapturePermission(); err == nil {
		fmt.Printf("recording permission: %s\n", p)
	}
}
