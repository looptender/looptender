package cortexrecall

func Rank(files []File, query string) []string {
	var out []string
	for _, r := range search(files, terms(query), DefaultMaxBytes) {
		out = append(out, r.Path)
	}
	return out
}

func Terms(query string) []string { return terms(query) }

func SplitFrontMatter(content []byte) (description, body string) {
	f, b := frontMatter(text(content))
	return f.description, b
}
