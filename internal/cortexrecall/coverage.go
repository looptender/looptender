package cortexrecall

import (
	"math"
	"sort"
	"strings"
)

const (
	coverageWindowLines = 3
	maxCoverExcerpt     = 600
)

type Cover struct {
	Path    string
	Share   float64
	Excerpt string
}

type coverUnit struct {
	text  string
	words map[string]int
}

func Coverage(files []File, query string, topK int) []Cover {
	ts := terms(query)
	if len(ts) == 0 || len(files) == 0 || topK <= 0 {
		return nil
	}
	ms := matchers(ts)
	units := make([][]coverUnit, len(files))
	df := make([]int, len(ms))
	for i, f := range files {
		fm, body := frontMatter(text(f.Content))
		units[i] = coverageUnits(fm, body)
		whole := wordCounts(f.Path + "\n" + fm.name + "\n" + fm.description + "\n" + body)
		for k, m := range ms {
			if countMatches(m, whole) > 0 {
				df[k]++
			}
		}
	}
	weights := make([]float64, len(ms))
	total := 0.0
	for k := range ms {
		weights[k] = math.Log(1 + float64(len(files))/float64(df[k]+1))
		total += weights[k]
	}
	var out []Cover
	for i, f := range files {
		var best Cover
		for _, u := range units[i] {
			got := 0.0
			for k, m := range ms {
				if countMatches(m, u.words) > 0 {
					got += weights[k]
				}
			}
			if share := got / total; share > best.Share {
				best = Cover{Path: f.Path, Share: share, Excerpt: clip(u.text, maxCoverExcerpt)}
			}
		}
		if best.Share > 0 {
			out = append(out, best)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		return out[i].Path < out[j].Path
	})
	if len(out) > topK {
		out = out[:topK]
	}
	return out
}

func coverageUnits(fm front, body string) []coverUnit {
	head := strings.TrimSpace(fm.name + "\n" + fm.description)
	units := []coverUnit{{text: head, words: wordCounts(head)}}
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	for j := range lines {
		t := strings.Join(lines[j:min(j+coverageWindowLines, len(lines))], "\n")
		units = append(units, coverUnit{text: t, words: wordCounts(t)})
	}
	return units
}
