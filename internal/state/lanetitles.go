package state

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
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/snapshot"
)

const LaneTitlesName = "lane-titles.json"

const (
	MaxLaneTitles = 64
	MaxLaneTitle  = 120
	maxLaneBytes  = 64 << 10
)

var ErrLaneTitles = errors.New("lane titles unavailable")

var laneKeyPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

type LaneTitles struct {
	Version   int         `json:"version"`
	CheckedAt time.Time   `json:"checkedAt"`
	Titles    []LaneTitle `json:"titles"`
}

type LaneTitle struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

func CleanLaneTitle(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > MaxLaneTitle {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:MaxLaneTitle-1])) + "…"
	}
	return s
}

func SaveLaneTitles(dir string, checkedAt time.Time, titles map[string]string) error {
	f := LaneTitles{Version: 1, CheckedAt: checkedAt.UTC(), Titles: []LaneTitle{}}
	keys := make([]string, 0, len(titles))
	for k := range titles {
		if laneKeyPattern.MatchString(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(f.Titles) >= MaxLaneTitles {
			break
		}
		if t := CleanLaneTitle(titles[k]); t != "" {
			f.Titles = append(f.Titles, LaneTitle{Key: k, Title: t})
		}
	}
	b, err := json.Marshal(f)
	if err != nil {
		return ErrLaneTitles
	}
	return saveAllowance(dir, LaneTitlesName, b)
}

func LoadLaneTitles(dir string) (*LaneTitles, error) {
	path := filepath.Join(dir, LaneTitlesName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxLaneBytes {
		return nil, ErrLaneTitles
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxLaneBytes {
		return nil, ErrLaneTitles
	}
	var f LaneTitles
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.Version != 1 || f.CheckedAt.IsZero() || f.Titles == nil || len(f.Titles) > MaxLaneTitles {
		return nil, ErrLaneTitles
	}
	for _, t := range f.Titles {
		if !laneKeyPattern.MatchString(t.Key) || t.Title == "" || CleanLaneTitle(t.Title) != t.Title {
			return nil, ErrLaneTitles
		}
	}
	return &f, nil
}
