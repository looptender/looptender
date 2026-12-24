package snapshot

import "runtime"

const markerSuffix = ".present"

func FileWords(short, name string) string { return fileWords(runtime.GOOS, short, name) }

func fileWords(goos, short, name string) string {
	if goos != "windows" {
		return short
	}
	return name + " and " + name + markerSuffix + " (whichever is there)"
}
