//go:build !darwin && !linux

package main

const skillDocumentsSupported = false

type skillDocumentTarget struct {
	path string
	doc  skillDocument
}

func resolveSkillDocument(skillDocumentRequest, skillDocumentMatch) (skillDocumentTarget, bool) {
	return skillDocumentTarget{}, false
}
func (skillDocumentTarget) save(skillDocumentRequest) bool { return false }
