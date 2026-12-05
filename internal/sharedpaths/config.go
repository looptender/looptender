package sharedpaths

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var remoteKey = regexp.MustCompile(`^remote\.([A-Za-z0-9][A-Za-z0-9_-]{0,63})\.(url|pushurl|fetch)$`)
var branchKey = regexp.MustCompile(`^branch\.([A-Za-z0-9][A-Za-z0-9_./-]{0,127})\.(remote|pushremote|merge)$`)
var remoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// configPolicy consumes Git's isolated --null --list output, not INI. Git
// normalizes section/key case; case-sensitive subsection bytes remain exact.
func configPolicy(raw []byte) error {
	if len(raw) > maxOutput || !utf8.Valid(raw) {
		return errUnavailable
	}
	if len(raw) == 0 || raw[len(raw)-1] != 0 {
		return errUnavailable
	}
	rows := bytes.Split(raw[:len(raw)-1], []byte{0})
	if len(rows) > 256 {
		return errUnavailable
	}
	seen := map[string]bool{}
	for _, row := range rows {
		k, v, explicit := bytes.Cut(row, []byte{'\n'})
		key, val := string(k), string(v)
		if len(k) == 0 || len(k) > 512 || len(v) > 4096 || seen[key] {
			return errUnavailable
		}
		seen[key] = true
		for _, c := range val {
			if c < 32 || c == 127 {
				return errUnavailable
			}
		}
		switch key {
		case "core.repositoryformatversion":
			if !explicit || val != "0" {
				return errUnavailable
			}
		case "core.bare":
			if !explicit || !strings.Contains("|false|no|off|0||", "|"+val+"|") {
				return errUnavailable
			}
		case "core.filemode", "core.logallrefupdates", "core.ignorecase", "core.precomposeunicode":
			if explicit {
				switch strings.ToLower(val) {
				case "true", "yes", "on", "1", "false", "no", "off", "0", "":
				default:
					return errUnavailable
				}
			}
		case "user.name", "user.email":
			if !explicit || val == "" {
				return errUnavailable
			}
		default:
			if !explicit || val == "" {
				return errUnavailable
			}
			if m := remoteKey.FindStringSubmatch(key); m != nil {
				if m[2] == "fetch" && !regexp.MustCompile(`^\+?refs/heads/[^ :]+:refs/remotes/`+regexp.QuoteMeta(m[1])+`/[^ :]+$`).MatchString(val) {
					return errUnavailable
				}
			} else if m := branchKey.FindStringSubmatch(key); m != nil {
				if m[2] == "merge" {
					if !strings.HasPrefix(val, "refs/heads/") || strings.IndexFunc(val, unicode.IsSpace) >= 0 {
						return errUnavailable
					}
				} else if val != "." && !remoteName.MatchString(val) {
					return errUnavailable
				}
			} else {
				return errUnavailable
			}
		}
	}
	for _, k := range []string{"core.repositoryformatversion", "core.bare", "core.filemode"} {
		if !seen[k] {
			return errUnavailable
		}
	}
	return nil
}
