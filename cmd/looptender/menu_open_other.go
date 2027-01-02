//go:build !darwin

package main

import (
	"context"
	"errors"
)

func menuOpenVerifyApp(context.Context, string, string) string {
	return "there is no menu app on this system"
}

func menuOpenDesktop(context.Context) string {
	return "there is no menu app on this system"
}

func menuOpenLaunch(context.Context, string, bool) error {
	return errors.New("there is no menu app on this system")
}
