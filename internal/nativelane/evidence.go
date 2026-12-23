package nativelane

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/gitexec"
)

const (
	EvidenceFound         = "found"
	EvidenceNotFound      = "not_found"
	EvidenceCouldNotCheck = "could_not_check"
)

const (
	EvidenceReasonAmbiguous = "ambiguous"
	EvidenceReasonLink      = "link_may_name_another_repository"
	EvidenceReasonGit       = "git_failed"
	EvidenceReasonTimeout   = "timed_out"
)

var evidenceReasonText = map[string]string{
	ReasonWorktreeMissing:    "the lane's worktree is gone",
	ReasonNotRecordedAtSpawn: "the lane's repository was not recorded when it was spawned",
	ReasonGitLinkChanged:     "the lane's worktree no longer points to the repository it was spawned with",
	EvidenceReasonAmbiguous:  "the short commit ID names more than one thing there",
	EvidenceReasonLink:       "it is not in the lane's own repository, and the link may name another one",
	EvidenceReasonGit:        "Git could not read the lane's repository",
	EvidenceReasonTimeout:    "reading the lane's repository took too long",
}

var evidenceBudget = 5 * time.Second

type EvidenceCommit struct {
	Commit string `json:"commit"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
	linked bool
}

func (c EvidenceCommit) Describe() string {
	switch c.Result {
	case EvidenceFound:
		return "evidence commit " + c.Commit + ": found in the lane's own repository"
	case EvidenceNotFound:
		return "evidence commit " + c.Commit + ": NOT FOUND in the lane's own repository"
	}
	return "evidence commit " + c.Commit + ": could not check (" + evidenceReasonText[c.Reason] + ")"
}

var (
	bareCommit  = regexp.MustCompile(`(?i)^[0-9a-f]{7,40}$`)
	namedCommit = regexp.MustCompile("(?i)(?:\\b(?:commits?|head)[ :=@`]+|/commits?/)([0-9a-f]{7,64})\\b|\\b([0-9a-f]{40})\\b")
)

func evidenceCommits(refs []string) []EvidenceCommit {
	var out []EvidenceCommit
	at := map[string]int{}
	add := func(id string, linked bool) {
		id = strings.ToLower(id)
		if !strings.ContainsAny(id, "0123456789") {
			return
		}
		if i, seen := at[id]; seen {
			out[i].linked = out[i].linked && linked
			return
		}
		at[id] = len(out)
		out = append(out, EvidenceCommit{Commit: id, linked: linked})
	}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if bareCommit.MatchString(ref) {
			if len(ref) == 40 || strings.ContainsAny(strings.ToLower(ref), "abcdef") {
				add(ref, false)
			}
			continue
		}
		linked := strings.Contains(ref, "://")
		for _, m := range namedCommit.FindAllStringSubmatch(ref, -1) {
			add(m[1]+m[2], linked)
		}
	}
	return out
}

func HandoffCommits(ctx context.Context, stateDir string, l Lane) []EvidenceCommit {
	if !l.Finished() {
		return nil
	}
	h := readHandoff(stateDir, l.ID)
	if !h.Valid {
		return nil
	}
	commits := evidenceCommits(h.evidence)
	if len(commits) == 0 {
		return nil
	}
	sp, _ := readSpawnFacts(stateDir, l.ID)
	reason := laneRepositoryProblem(l, sp)
	if reason == "" {
		reason = lookUpCommits(ctx, sp.GitDir, commits)
	}
	for i := range commits {
		c := &commits[i]
		switch {
		case c.Result == "":
			c.Result, c.Reason = EvidenceCouldNotCheck, reason
		case c.Result == EvidenceNotFound && c.linked:
			c.Result, c.Reason = EvidenceCouldNotCheck, EvidenceReasonLink
		}
	}
	return commits
}

func laneRepositoryProblem(l Lane, sp SpawnFacts) string {
	if fi, err := os.Lstat(l.Worktree); l.Worktree == "" || err != nil || !fi.IsDir() {
		return ReasonWorktreeMissing
	}
	if sp.GitDir == "" || sp.CommonDir == "" {
		return ReasonNotRecordedAtSpawn
	}
	if link, err := readGitLink(l.Worktree); err != nil || link != sp.GitDir {
		return ReasonGitLinkChanged
	}
	return ""
}

func lookUpCommits(ctx context.Context, gitDir string, commits []EvidenceCommit) string {
	ctx, cancel := context.WithTimeout(ctx, evidenceBudget)
	defer cancel()
	var in strings.Builder
	for _, c := range commits {
		in.WriteString(c.Commit + "\n")
	}
	cmd := gitexec.Isolated(ctx, os.Environ(), "-c", "core.disambiguate=commit", "--git-dir="+gitDir, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	cmd.Dir = gitDir
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader(in.String())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return EvidenceReasonTimeout
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if err != nil || len(lines) != len(commits) {
		return EvidenceReasonGit
	}
	for i, line := range lines {
		c := &commits[i]
		first, rest, _ := strings.Cut(line, " ")
		switch {
		case rest == "missing":
			if stderr.Len() == 0 {
				c.Result = EvidenceNotFound
			}
		case rest == "ambiguous" || !strings.HasPrefix(first, c.Commit):
			c.Result, c.Reason = EvidenceCouldNotCheck, EvidenceReasonAmbiguous
		case rest == "commit":
			c.Result = EvidenceFound
		default:
			c.Result = EvidenceNotFound
		}
	}
	return EvidenceReasonGit
}
