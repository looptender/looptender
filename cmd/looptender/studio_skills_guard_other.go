//go:build !darwin && !linux

package main

type studioSkillGuard struct{}

type studioSkillPast map[struct{}]bool

func (p studioSkillPast) remember(string, []string) {}

func newStudioSkillGuard(string, string, []string, studioSkillPast) *studioSkillGuard {
	return &studioSkillGuard{}
}

func (g *studioSkillGuard) shown(string) string { return "" }

func (g *studioSkillGuard) unchanged() bool { return false }
