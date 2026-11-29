//go:build !darwin && !linux

package main

import "os"

func upgradeOpenFile(string, bool) (*os.File, error) { return nil, errMemoryUpgrade }
func upgradeTempName() (string, error)               { return "", errMemoryUpgrade }
