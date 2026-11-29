//go:build !unix && !windows

package textfile

func openRegular(string) (inputFile, error) { return nil, ErrUnsupported }

func openRegularNoFollow(string) (inputFile, error) { return nil, ErrUnsupported }
