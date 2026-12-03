//go:build !darwin && !linux && !windows

package admission

import "os"

const supported = false

func openFile(string, bool, bool) (*os.File, error) { return nil, ErrUnsupported }
func safeLeaf(*os.File) error                       { return ErrUnsupported }
func take(*os.File) error                           { return ErrUnsupported }
func drop(*os.File) error                           { return ErrUnsupported }
func pending(*os.File) (bool, error)                { return false, ErrUnsupported }

func leafInfo(string) (os.FileInfo, error) { return nil, ErrUnsupported }
