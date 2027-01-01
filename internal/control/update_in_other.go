//go:build !unix

package control

import "os"

func UpdateHoldIn(root *os.Root, maxBytes int64, validate func([]byte) error, fn func(*File) error) (File, error) {
	if validate == nil {
		return UpdateChecked(root.Name(), fn)
	}
	return UpdateCheckedValidated(root.Name(), maxBytes, validate, fn)
}
