package nativelane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/snapshot"
)

type source struct {
	repo string
	base string
	args []string
}

func laneSource(ctx context.Context, r Request, d Deps, laneGit bool) (source, error) {
	gitOut := d.GitOutput
	if gitOut == nil {
		gitOut = RunGitOutput
	}
	s := source{repo: r.Repo, base: r.Base}
	shared, err := gitexec.SharedFolder(r.Repo)
	if errors.Is(err, gitexec.ErrNoGitFolder) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("native lanes: %w", err)
	}
	if shared.Linked {
		commit := func(dir string) string {
			out, err := gitOut(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", r.Base+"^{commit}")
			if err != nil || !hexCommit.MatchString(out) {
				return ""
			}
			return out
		}
		here := commit(r.Repo)
		if here == "" {
			return s, fmt.Errorf("native lanes: --base %q is not a commit in the repository", r.Base)
		}
		s.repo = shared.Folder
		if commit(shared.Folder) != here {
			s.base = here
		}
	}
	s.args, err = laneFilters(ctx, r, s, shared, gitOut, laneGit)
	return s, err
}

func laneFilters(ctx context.Context, r Request, s source, shared gitexec.Shared, gitOut func(context.Context, string, ...string) (string, error), laneGit bool) ([]string, error) {
	listing, err := gitOut(ctx, s.repo, "config", "--list", "--show-scope", "-z")
	if err != nil {
		return nil, fmt.Errorf("native lanes: reading the repository's Git settings: %w", err)
	}
	filters, err := gitexec.Filters(listing, laneGit)
	if err != nil {
		return nil, fmt.Errorf("native lanes: %w", err)
	}
	if len(filters) == 0 {
		return nil, nil
	}
	programs, err := gitOut(ctx, s.repo, "--exec-path")
	if err != nil {
		return nil, fmt.Errorf("native lanes: reading Git's own folder: %w", err)
	}
	places := gitexec.Places{
		Folders:  []string{r.Repo, shared.Folder},
		Writable: codexreach.Of(r.LoopAgents...).WithTemporaryFolders().Holding,
		Programs: gitexec.ProgramFolders(programs),
		InTree: func(words []string) bool {
			out, err := gitOut(ctx, s.repo, append([]string{"ls-tree", "-z", "--name-only", "--full-tree", s.base, "--"}, words...)...)
			return err != nil || out != ""
		},
	}
	if shared.Top != "" {
		places.Folders = append(places.Folders, shared.Top)
	}
	if filepath.Base(shared.Folder) == ".git" {
		places.Folders = append(places.Folders, filepath.Dir(shared.Folder))
	}
	var args []string
	for _, f := range filters {
		refused := f.Refused(places, "smudge", "process")
		if refused == nil {
			continue
		}
		used, err := filterUsed(ctx, s, shared, listing, f.Name, gitOut)
		if err != nil {
			return nil, err
		}
		if used {
			return nil, fmt.Errorf("native lanes: this repository's files use a content filter that Looptender does not run: %w", refused)
		}
		args = append(args, f.Stop()...)
	}
	return args, nil
}

func filterUsed(ctx context.Context, s source, shared gitexec.Shared, listing, name string, gitOut func(context.Context, string, ...string) (string, error)) (bool, error) {
	rule := "filter=" + name
	lines, err := gitOut(ctx, s.repo, "grep", "-h", "-a", "--no-line-number", "--no-column", "--no-color", "-F", "-e", rule, s.base, "--", ":(glob)**/.gitattributes")
	if err == nil && attributesUse(lines, rule) {
		return true, nil
	}
	if err != nil && !foundNothing(err) {
		if _, missing := gitOut(ctx, s.repo, "rev-parse", "--verify", "--quiet", "--end-of-options", s.base+"^{commit}"); !foundNothing(missing) {
			return false, fmt.Errorf("native lanes: reading the repository's Git attributes: %w", err)
		}
	}
	files := []string{filepath.Join(shared.Folder, "info", "attributes"), "/etc/gitattributes"}
	if strings.Contains(listing, "\x00core.attributesfile\n") {
		out, err := gitOut(ctx, s.repo, "config", "--type=path", "--get", "core.attributesfile")
		if err != nil {
			return false, fmt.Errorf("native lanes: reading the repository's Git attributes: %w", err)
		}
		files = append(files, out)
	} else if personal := os.Getenv("XDG_CONFIG_HOME"); personal != "" {
		files = append(files, filepath.Join(personal, "git", "attributes"))
	} else if home, err := os.UserHomeDir(); err == nil {
		files = append(files, filepath.Join(home, ".config", "git", "attributes"))
	}
	for _, file := range files {
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if body, err := snapshot.ReadFile(file); err != nil || attributesUse(string(body), rule) {
			return true, nil
		}
	}
	return false, nil
}

func foundNothing(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

func attributesUse(attributes, rule string) bool {
	for _, line := range strings.Split(attributes, "\n") {
		words := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' })
		if len(words) > 1 && !strings.HasPrefix(words[0], "#") && slices.Contains(words[1:], rule) {
			return true
		}
	}
	return false
}
