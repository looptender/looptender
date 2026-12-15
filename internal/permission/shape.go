package permission

import (
	"slices"
	"strings"
)

const (
	MaxShown      = 120
	MaxWord       = 32
	MaxMixedWord  = 16
	shownCharsSet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/-"
)

var ShownPrograms = []string{"cargo", "cat", "go", "git", "gh", "grep", "head", "ls", "make", "mkdir", "node", "npm", "npx", "pnpm", "pytest", "python3", "rg", "swift", "tail", "wc", "yarn"}

var SecretWords = []string{"token", "secret", "passw", "apikey", "api-key", "api_key", "auth", "cred", "bearer", "private-key", "privatekey"}

var SecretPrefixes = []string{"ghp_", "gho_", "ghs_", "ghu_", "github_pat_", "glpat-", "sk-", "xox", "AKIA", "ASIA", "AIza"}

func Shown(command string) bool {
	if command == "" || len(command) > MaxShown {
		return false
	}
	words := strings.Split(command, " ")
	if !slices.Contains(ShownPrograms, words[0]) {
		return false
	}
	for _, w := range words {
		if !shownWord(w) {
			return false
		}
	}
	return true
}

func shownWord(w string) bool {
	if w == "" || len(w) > MaxWord || strings.HasPrefix(w, "/") {
		return false
	}
	letters, digits := false, false
	for _, c := range w {
		if !strings.ContainsRune(shownCharsSet, c) {
			return false
		}
		letters = letters || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		digits = digits || (c >= '0' && c <= '9')
	}
	if len(w) > MaxMixedWord && digits {
		return false
	}
	lower := strings.ToLower(w)
	for _, s := range SecretWords {
		if strings.Contains(lower, s) {
			return false
		}
	}
	for _, p := range SecretPrefixes {
		if len(w) >= len(p) && strings.EqualFold(w[:len(p)], p) {
			return false
		}
	}
	return true
}
