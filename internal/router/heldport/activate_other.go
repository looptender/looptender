//go:build unix && !darwin && !linux

package heldport

import "errors"

func activate(string) ([]int, error) {
	return nil, errors.New("this system's service manager hands over no socket")
}
