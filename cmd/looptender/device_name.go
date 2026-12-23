package main

import (
	"fmt"
	"io"
	"os"
)

var deviceName = func() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return awayOneLine(clip(h, dockMaxText))
}

func printDevice(w io.Writer, format, device string) {
	if device != "" {
		fmt.Fprintf(w, format, device)
	}
}

func openStudioLocally(device string) string {
	if device == "" {
		return "Open Studio on the computer that runs it."
	}
	return "Open Studio on " + device + "."
}
