package main

import (
	"fmt"
	"io"
)

const (
	initReportTelegram = "telegram"
	initReportOff      = "off"
)

func printInitReport(w io.Writer, o initOptions) {
	if o.report == initReportTelegram {
		fmt.Fprintln(w, "Reports: this loop's state goes to the Telegram chat paired on this device, from its first turn.")
	}
}
