//go:build !unix

package telegram

import "os"

func privateFile(os.FileInfo) bool { return true }
