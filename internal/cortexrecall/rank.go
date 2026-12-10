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

type FrontMatter struct {
	Name        string
	Description string
	Type        string
}

func ParseFrontMatter(content []byte) (FrontMatter, string) {
	f, body := frontMatter(text(content))
	return FrontMatter{Name: f.name, Description: f.description, Type: f.typ}, body
}
