//go:build !darwin && !linux

package main

import (
	"github.com/looptender/looptender/internal/snapshot"
	"os"
)

func freezeSupported() bool                          { return false }
func openFreezeRecord(path string) (*os.File, error) { return snapshot.OpenRecord(path) }
func syncFreezeDirectory(path string) error          { return errFreezeUnavailable }

func freezeNativeID(info os.FileInfo) string { return "" }
