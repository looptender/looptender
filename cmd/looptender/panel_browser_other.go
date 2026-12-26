//go:build !windows

package main

import "errors"

var panelWindowsBrowser = func(string) (string, error) {
	return "", errors.New("the default web browser could not be determined")
}
