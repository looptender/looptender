package nativelane

import (
	"errors"
	"regexp"
)

const (
	ThreadRequestVersion = 2
	ViaBBPlugin          = "bb-plugin"
	ViaBBPluginTool      = "bb-plugin-tool"
)

func KnownThreadVia(via string) bool { return via == ViaBBPlugin || via == ViaBBPluginTool }

var requestThread = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

type ThreadBinding struct {
	Thread          string `json:"thread"`
	OwnerThread     string `json:"ownerThread"`
	OwnerGeneration uint64 `json:"ownerGeneration"`
}

func (b ThreadBinding) valid() bool {
	owner := b.OwnerThread == "" && b.OwnerGeneration == 0 || requestThread.MatchString(b.OwnerThread) && b.OwnerGeneration > 0
	return requestThread.MatchString(b.Thread) && owner
}

func readyRequestFolder(stateDir string) error {
	err := CheckRequestFolder(stateDir)
	if errors.Is(err, ErrNoRequestFolder) {
		if err := EnsureRequestsDir(stateDir); err != nil {
			return err
		}
		err = CheckRequestFolder(stateDir)
	}
	if errors.Is(err, ErrFolderHolds) {
		return nil
	}
	return err
}
