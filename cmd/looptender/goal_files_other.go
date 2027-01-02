//go:build !unix

package main

const goalFilesOnThisSystem = false

func listGoalFolder(string) ([]goalFileSeen, []string, error) {
	return nil, nil, errGoalFilesUnsupported
}

func readGoalFile(string, string) ([]byte, goalFileSeen, string) {
	return nil, goalFileSeen{}, goalFileUnread
}

func appendGoalFile(string, string, uint64, uint64, func([]byte) ([]byte, string)) (goalFileSeen, bool, string) {
	return goalFileSeen{}, false, goalFileNotWritten
}

func createGoalFolderMarker(string, []byte) error { return errGoalFilesUnsupported }

func readGoalFolderMarker(string) ([]byte, error) { return nil, errGoalFilesUnsupported }
