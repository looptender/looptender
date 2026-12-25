package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	clientsName   = "clients.json"
	clientsLock   = "clients"
	maxClients    = 8
	maxClientsSz  = 16 << 10
	clientRewrite = time.Hour
	clientFresh   = 7 * 24 * time.Hour
)

var clientNames = map[string]bool{"bb-plugin": true, "macos-menu": true}

var clientVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,31}$`)

type clientsFile struct {
	Version int            `json:"version"`
	Clients []clientReport `json:"clients"`
}

type clientReport struct {
	Name          string    `json:"name"`
	ClientVersion string    `json:"clientVersion"`
	CLIVersion    string    `json:"cliVersion"`
	SeenAt        time.Time `json:"seenAt"`
}

func parseClientFlag(v string) (name, ver string, ok bool) {
	i := strings.LastIndexByte(v, '@')
	if i <= 0 {
		return "", "", false
	}
	name, ver = v[:i], v[i+1:]
	if !clientNames[name] || !clientVersionPattern.MatchString(ver) {
		return "", "", false
	}
	return name, ver, true
}

func recordClient(panelDir, name, ver string, now time.Time) {
	dir := panelClientsDir(panelDir)
	if dir == "" {
		return
	}
	before, err := snapshot.Lstat(dir)
	if err != nil || !before.IsDir() || registry.CheckDirectory(dir) != nil {
		return
	}
	l, err := lock.AcquireNamed(dir, clientsLock)
	if err != nil {
		return
	}
	defer l.Release()
	if after, err := snapshot.Lstat(dir); err != nil || !os.SameFile(before, after) {
		l.Release()
		_ = os.Remove(filepath.Join(dir, clientsLock+".lock"))
		_ = os.Remove(dir)
		return
	}
	f, err := loadClients(dir)
	if err != nil || f == nil {
		f = &clientsFile{Version: 1}
	}
	r := clientReport{Name: name, ClientVersion: ver, CLIVersion: dockBuildLabel(version), SeenAt: now.UTC()}
	kept := []clientReport{r}
	for _, c := range f.Clients {
		if c.Name != name {
			kept = append(kept, c)
		} else if c.ClientVersion == r.ClientVersion && c.CLIVersion == r.CLIVersion && now.Sub(c.SeenAt) >= 0 && now.Sub(c.SeenAt) < clientRewrite {
			return
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].SeenAt.After(kept[j].SeenAt) })
	if len(kept) > maxClients {
		kept = kept[:maxClients]
	}
	f.Version, f.Clients = 1, kept
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	_ = control.WritePrivateFile(filepath.Join(dir, clientsName), b)
}

func noteClient(value, panelDir string) {
	if value == "" {
		return
	}
	if name, ver, ok := parseClientFlag(value); ok {
		recordClient(panelDir, name, ver, time.Now())
	}
}

func panelClientsDir(path string) string {
	if path != "" {
		return path
	}
	base, err := panelStateBase()
	if err != nil {
		return ""
	}
	if other := panelRunningUnderOtherName(base); other != "" {
		return other
	}
	return filepath.Join(base, panelDirName(), "panel")
}

var errClients = errors.New("client reports unavailable")

func loadClients(dir string) (*clientsFile, error) {
	path := filepath.Join(dir, clientsName)
	info, err := snapshot.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxClientsSz {
		return nil, errClients
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxClientsSz {
		return nil, errClients
	}
	var f clientsFile
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.Version != 1 || len(f.Clients) > maxClients {
		return nil, errClients
	}
	seen := map[string]bool{}
	for _, c := range f.Clients {
		if !clientNames[c.Name] || seen[c.Name] || !clientVersionPattern.MatchString(c.ClientVersion) || dockBuildLabel(c.CLIVersion) != c.CLIVersion || c.SeenAt.IsZero() {
			return nil, errClients
		}
		seen[c.Name] = true
	}
	return &f, nil
}
