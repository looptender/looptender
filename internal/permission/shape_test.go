package permission

import (
	"strings"
	"testing"
)

func TestOnlyACommandInTheSafeShapeIsShown(t *testing.T) {
	for command, want := range map[string]bool{
		"git status --short":                   true,
		"npm test":                             true,
		"go test ./internal/away -run Example": true,
		"gh auth login --with-token ghp_EXAMPLE0example0EXAMPLE0":  false,
		"tool --key sk-example-0000":                               false,
		"git push sk-example":                                      false,
		"git log SK-example":                                       false,
		"aws configure set aws_access_key_id AKIAEXAMPLE000000000": false,
		"git fetch AKIAEXAMPLE":                                    false,
		"curl https://user:pass@api.example.com/":                  false,
		"deploy --token=abc123":                                    false,
		"git commit --author=example":                              false,
		"cat /home/example/notes.txt":                              false,
		"run a1b2c3d4e5f6a7b8c9d0":                                 false,
		"git checkout a1b2c3d4e5f6a7b8c9d0":                        false,
		"git checkout a1b2c3d4e5f6a7b8":                            true,
		"git checkout example-branch-name-for-notes":               true,
		"git checkout example-branch-name-for-notes-and-more":      false,
		"git commit -m 'example'":                                  false,
		`git commit -m "example"`:                                  false,
		"git  status":                                              false,
		"git status\t--short":                                      false,
		" git status":                                              false,
		"git status ":                                              false,
		"git status; rm -rf example":                               false,
		"git status && echo ok":                                    false,
		"git status | cat":                                         false,
		"git status $(echo ok)":                                    false,
		"git show HEAD~1":                                          false,
		"rm -rf example":                                           false,
		"npm run xoxb-example":                                     false,
		"npm run AIzaExample":                                      false,
		"git clone glpat-example":                                  false,
		"git clone github_pat_example":                             false,
		"":                                                         false,
		"git log -n 123456":                                        true,
		"git diff --stat":                                          true,
		"go test ./internal/away -run TestAway":                    true,
		"cat docs/keyboard.md":                                     true,
		"git show author.go":                                       false,
		"curl -H Bearer example":                                   false,
		"npm run --TOKEN example":                                  false,
		"export GITHUB_TOKEN":                                      false,
		"ls private-key.pem":                                       false,
		"git log -n 1234567890123456":                              true,
		"git log -n 12345678901234567":                             false,
		"npx tool --token Ab12Cd34Ef56Gh78":                        false,
		"gh secret set NAME --body hunter":                         false,
		"gh auth status":                                           false,
		"npm run --Password example":                               false,
		"npm run set-apikey example":                               false,
		"git log --author example":                                 false,
		"npm run cred-example":                                     false,
		"ls " + strings.Repeat("a ", 59):                           false,
		"ls " + strings.Repeat("a ", 58) + "a":                     true,
	} {
		if got := Shown(command); got != want {
			t.Errorf("Shown(%q) = %t, want %t", command, got, want)
		}
	}
}
