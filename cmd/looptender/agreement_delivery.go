package main

import (
	"bytes"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
)

func init() { prompt.WorkingAgreementObserver = loopWorkingAgreement }

func loopWorkingAgreement(stateDir string) prompt.WorkingAgreement {
	if stateDir == "" {
		return prompt.WorkingAgreement{}
	}
	bound, err := control.LoadMemoryDir(stateDir)
	if err != nil {
		return prompt.WorkingAgreement{Unusable: "this loop's memory directory record could not be read"}
	}
	if bound == nil {
		return prompt.WorkingAgreement{}
	}
	dir := filepath.Dir(bound.Path)
	slug, registered, err := agreementProjectOf(bound.Path)
	if err != nil {
		if _, serr := os.Lstat(filepath.Join(dir, agreementFileName)); serr != nil {
			return prompt.WorkingAgreement{}
		}
		return prompt.WorkingAgreement{Unusable: "the Cortex project registry could not be read"}
	}
	if !registered {
		return prompt.WorkingAgreement{}
	}
	rep := agreementShow(dir, slug)
	switch rep.Status {
	case agreementStatusUnset:
		if agreementWasConfirmed(slug) {
			return prompt.WorkingAgreement{Project: slug, Unusable: "agreement.json is missing since a person confirmed it"}
		}
		return prompt.WorkingAgreement{}
	case agreementStatusConfirmed:
		if rep.Agreement == nil || rep.Agreement.Project != slug {
			return prompt.WorkingAgreement{Project: slug, Unusable: "agreement.json is for another project"}
		}
		var items bytes.Buffer
		printAgreementItems(&items, *rep.Agreement)
		return prompt.WorkingAgreement{Project: slug, Items: items.String()}
	case agreementStatusUnavail:
		return prompt.WorkingAgreement{Project: slug, Unusable: rep.Reason}
	}
	return prompt.WorkingAgreement{Project: slug, Unusable: rep.Status}
}

func agreementProjectOf(memoryDir string) (string, bool, error) {
	base, err := cortexProjectsRoot()
	if err != nil {
		return "", false, err
	}
	reg, err := loadCortexRegistry(base)
	if err != nil {
		return "", false, err
	}
	for _, p := range reg.Projects {
		if filepath.Join(base, p.Slug, "memory") == memoryDir {
			return p.Slug, true, nil
		}
	}
	return "", false, nil
}

func agreementWasConfirmed(slug string) bool {
	dig, err := agreementDigestFolder(false)
	if err != nil {
		return false
	}
	defer dig.close()
	_, err = dig.read(slug + ".json")
	return err == nil
}
