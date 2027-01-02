//go:build !unix

package main

const goalFilesOnThisSystem = false

type goalFolderHandle struct{}

func openGoalFolder(string) (*goalFolderHandle, error) { return nil, errGoalFilesUnsupported }

func (g *goalFolderHandle) close() {}

func (g *goalFolderHandle) list() ([]goalFileSeen, []string, error) {
	return nil, nil, errGoalFilesUnsupported
}

func (g *goalFolderHandle) stat(string) (goalFileSeen, string) { return goalFileSeen{}, goalFileUnread }

func (g *goalFolderHandle) read(string) ([]byte, goalFileSeen, string) {
	return nil, goalFileSeen{}, goalFileUnread
}

func (g *goalFolderHandle) append(string, uint64, uint64, func([]byte) ([]byte, string)) (goalFileSeen, bool, string) {
	return goalFileSeen{}, false, goalFileNotWritten
}

func (g *goalFolderHandle) createMarker([]byte) error { return errGoalFilesUnsupported }

func (g *goalFolderHandle) readMarker() ([]byte, error) { return nil, errGoalFilesUnsupported }
