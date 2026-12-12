//go:build !darwin && !linux

package main

type studioSkillGuard struct{}

func newStudioSkillGuard(string, string) *studioSkillGuard { return &studioSkillGuard{} }

func (g *studioSkillGuard) shown(string) string { return "" }
