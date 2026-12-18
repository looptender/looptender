package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

var coordinatorProfileName = regexp.MustCompile(`^("[a-zA-Z0-9_.-]+"|'[a-zA-Z0-9_.-]+'|[a-zA-Z_][a-zA-Z0-9_.-]*)$`)

func coordinatorProfilePresence(a config.Agent) string {
	if a.Adapter != "codex" || a.Codex == nil {
		return "not applicable"
	}
	selected, defined := false, false
	args := a.Codex.ExtraArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		var setting string
		switch {
		case arg == "-c" || arg == "--config":
			i++
			if i == len(args) {
				return "ambiguous"
			}
			setting = args[i]
		case strings.HasPrefix(arg, "--config="):
			setting = strings.TrimPrefix(arg, "--config=")
		case strings.HasPrefix(arg, "-c"):
			setting = strings.TrimPrefix(arg[2:], "=")
		case arg == "--profile" || strings.HasPrefix(arg, "--profile=") || strings.HasPrefix(arg, "-p") || arg == "--":
			return "ambiguous"
		default:
			continue
		}
		key, value, ok := strings.Cut(setting, "=")
		if !ok || strings.ContainsAny(setting, "\r\n") {
			return "ambiguous"
		}
		root, _, nested := strings.Cut(strings.TrimSpace(key), ".")
		root = strings.TrimSpace(root)
		switch strings.Trim(root, `"'`) {
		case "profile", "profiles":
			return "ambiguous"
		case "permissions":
			defined = true
		case "default_permissions":
			if root != "default_permissions" && root != `"default_permissions"` && root != "'default_permissions'" {
				return "ambiguous"
			}
			value = strings.TrimSpace(value)
			if selected || nested || !coordinatorProfileName.MatchString(value) {
				return "ambiguous"
			}
			switch value {
			case "true", "false", "inf", "nan":
				return "ambiguous"
			}
			selected = true
		}
	}
	if selected {
		return "present"
	}
	if defined {
		return "ambiguous"
	}
	return "missing"
}

func lanesCodexProfileCommand(e env, args []string) int {
	fs, path := lanesNativeFlags("codex-profile")
	coordinator := fs.Bool("coordinator", false, "print a Git permission profile for review only, for the primary Codex route's linked worktree")
	cfg, code := lanesNativeParse(e, "codex-profile", fs, path, args)
	if code >= 0 {
		return code
	}
	if !*coordinator || fs.NArg() != 0 {
		e.errf("usage: looptender lanes codex-profile --coordinator -c CONFIG")
		return exitUsage
	}
	a := cfg.Loop.Agent
	if a.Adapter != "codex" || a.Codex == nil {
		e.errf("lanes codex-profile needs a headless Codex primary route")
		return exitUsage
	}
	for _, arg := range a.Codex.ExtraArgs {
		flag, _, _ := strings.Cut(arg, "=")
		if flag == "--cd" || flag == "--worktree" || strings.HasPrefix(arg, "-C") {
			e.errf("lanes codex-profile cannot identify the coordinator's worktree when extra_args can change it")
			return exitFailed
		}
	}
	profile, ok := coordinatorGitProfile(e.ctx, a.Codex.Workdir)
	if e.ctx.Err() != nil {
		e.errf("lanes codex-profile cancelled")
		return exitFailed
	}
	if !ok {
		e.errf("lanes codex-profile needs codex.workdir at the root of a linked Git worktree with unambiguous paths and no glob or control characters")
		e.errf("Check the Git links and look for symlinks, hard links to protected files or special files in the worktree's Git folder and the shared objects, refs and logs.")
		return exitFailed
	}
	e.errf("Recommendation only. Review before use. Nothing was changed and effective access was not checked.")
	e.errf("Writing shared objects and refs would let the coordinator delete unpushed work and move other branches.")
	if e.ctx.Err() != nil {
		return exitFailed
	}
	if _, err := io.WriteString(e.stdout, profile); err != nil {
		return exitFailed
	}
	return exitOK
}

func coordinatorGitProfile(ctx context.Context, workdir string) (string, bool) {
	top, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		return "", false
	}
	gitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	cmd := gitexec.Isolated(gitCtx, envvar.WithoutSupervisorSession(os.Environ()),
		"-C", top, "rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	cancel()
	records, terminated := strings.CutSuffix(string(out), "\n")
	paths := strings.Split(records, "\n")
	if err != nil || !terminated || len(paths) != 3 || paths[0] != top {
		return "", false
	}
	admin, common := paths[1], paths[2]
	if filepath.Base(common) != ".git" || filepath.Dir(admin) != filepath.Join(common, "worktrees") {
		return "", false
	}
	for _, p := range paths {
		if config.CodexWritableRootProblem(p) != "" || strings.ContainsAny(p, `\*?[]{}`) || strings.IndexFunc(p, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return "", false
		}
		if real, err := filepath.EvalSymlinks(p); err != nil || real != p {
			return "", false
		}
	}
	link := filepath.Join(top, ".git")
	if !coordinatorGitPointer(link, "gitdir: ", admin) ||
		!coordinatorGitPointer(filepath.Join(admin, "commondir"), "", common) ||
		!coordinatorGitPointer(filepath.Join(admin, "gitdir"), "", link) {
		return "", false
	}
	return renderCoordinatorProfile(ctx, link, admin, common)
}

func coordinatorGitPointer(path, prefix, expected string) bool {
	raw, _, err := textfile.ReadRegularNoFollow(path, 8192)
	if err != nil {
		return false
	}
	target, ok := strings.CutPrefix(strings.TrimSuffix(string(raw), "\n"), prefix)
	if !ok {
		return false
	}
	relative, err := filepath.Rel(filepath.Dir(path), expected)
	return target == expected || err == nil && target == relative
}

func walkCoordinatorFiles(ctx context.Context, dir string, skip map[string]bool, visit func(os.DirEntry) bool) bool {
	if ctx.Err() != nil {
		return false
	}
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	for ctx.Err() == nil {
		batch, err := f.ReadDir(128)
		if err == io.EOF {
			return ctx.Err() == nil
		}
		if err != nil {
			return false
		}
		for _, child := range batch {
			if ctx.Err() != nil {
				return false
			}
			path := filepath.Join(dir, child.Name())
			if skip[path] {
				continue
			}
			if child.IsDir() {
				if !walkCoordinatorFiles(ctx, path, skip, visit) {
					return false
				}
			} else if !child.Type().IsRegular() || !visit(child) {
				return false
			}
		}
	}
	return false
}

type coordinatorFileID struct{ dev, ino uint64 }

func coordinatorProfilePathsOK(ctx context.Context, entries []nativelane.ProfileEntry) bool {
	var writable []string
	protected := make(map[string]bool)
	linked := make(map[coordinatorFileID]bool)
	record := func(info os.FileInfo) bool {
		id, ok := state.IdentityOf(info)
		if ok && id.Nlink > 1 {
			linked[coordinatorFileID{id.Dev, id.Ino}] = true
		}
		return ok
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return false
		}
		info, err := os.Lstat(entry.Path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false
		}
		if entry.Access == "write" {
			if !info.IsDir() {
				return false
			}
			writable = append(writable, entry.Path)
			continue
		}
		protected[entry.Path] = true
		if info.IsDir() {
			if !walkCoordinatorFiles(ctx, entry.Path, nil, func(child os.DirEntry) bool {
				info, err := child.Info()
				return err == nil && record(info)
			}) {
				return false
			}
		} else if !info.Mode().IsRegular() || !record(info) {
			return false
		}
	}
	allowed := func(child os.DirEntry) bool {
		if len(linked) == 0 {
			return true
		}
		info, err := child.Info()
		if err != nil {
			return false
		}
		id, ok := state.IdentityOf(info)
		return ok && !linked[coordinatorFileID{id.Dev, id.Ino}]
	}
	for _, dir := range writable {
		if !walkCoordinatorFiles(ctx, dir, protected, allowed) {
			return false
		}
	}
	return ctx.Err() == nil
}

func renderCoordinatorProfile(ctx context.Context, link, admin, common string) (string, bool) {
	var b strings.Builder
	b.WriteString("[permissions.looptender-coordinator]\nextends = \":workspace\"\n\n[permissions.looptender-coordinator.filesystem]\n")
	entries := []nativelane.ProfileEntry{
		{Path: admin, Access: "write"},
		{Path: filepath.Join(common, "objects"), Access: "write"},
		{Path: filepath.Join(common, "refs"), Access: "write"},
		{Path: filepath.Join(common, "logs"), Access: "write"},
		{Path: link, Access: "read"},
		{Path: filepath.Join(common, "objects", "info"), Access: "read"},
		{Path: filepath.Join(admin, "commondir"), Access: "read"},
		{Path: filepath.Join(admin, "gitdir"), Access: "read"},
		{Path: filepath.Join(admin, "config.worktree"), Access: "read"},
		{Path: filepath.Join(admin, "locked"), Access: "read"},
	}
	if !coordinatorProfilePathsOK(ctx, entries) {
		return "", false
	}
	for _, entry := range entries {
		fmt.Fprintf(&b, "%q = %q\n", entry.Path, entry.Access)
	}
	return b.String(), true
}
