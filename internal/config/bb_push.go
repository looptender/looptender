package config

import (
	"errors"
	"path/filepath"
	"strings"
)

// BBPushReport explicitly pins one existing notification conversation.
// It never configures BB channels, credentials, devices or thread preferences.
type BBPushReport struct {
	CLI         string `yaml:"cli"`
	Thread      string `yaml:"thread"`
	Project     string `yaml:"project"`
	Environment string `yaml:"environment"`
	Host        string `yaml:"host"`
}

func (r Report) BBPushThread() string {
	if r.BBPush == nil {
		return ""
	}
	return r.BBPush.Thread
}

func (r Report) ValidateBBPush() error {
	bad := errors.New("loop.report: bb-push requires exclusive format/scheme, absolute CLI, complete identity pins and only await_user, child_error or complete events")
	if r.Format != "bb-push" {
		if r.BBPush != nil || r.Scheme == "bb-push" {
			return bad
		}
		return nil
	}
	b := r.BBPush
	if b == nil || r.Scheme != "bb-push" || r.Delivery != "" || r.URLEnv != "" || r.SecretEnv != "" || r.SecretFile != "" || r.UserEnv != "" || !filepath.IsAbs(b.CLI) || strings.ContainsRune(b.CLI, 0) {
		return bad
	}
	for _, s := range []string{b.Thread, b.Project, b.Environment, b.Host} {
		if len(s) == 0 || len(s) > 256 || s[0] == '-' {
			return bad
		}
		for _, c := range s {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
				return bad
			}
		}
	}
	if len(r.Events) == 0 {
		return bad
	}
	for _, e := range r.Events {
		if e != "await_user" && e != "child_error" && e != "complete" {
			return bad
		}
	}
	return nil
}
