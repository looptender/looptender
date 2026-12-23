package main

import (
	"fmt"
	"io"
	"os"
)

const openStudioLocally = "Open Studio on the computer running Looptender."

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
