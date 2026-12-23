package cortexrecords

import (
	"errors"
	"unicode/utf8"
)

type RefusedFile struct {
	RelativePath string
	Code         RefusalCode
}

func RefusedFiles(files []MarkdownFile) []RefusedFile {
	var out []RefusedFile
	for _, f := range files {
		var refusal *RefusalError
		if errors.As(fileRefusal(f), &refusal) {
			out = append(out, RefusedFile{RelativePath: f.RelativePath, Code: refusal.Code})
		}
	}
	return out
}

func fileRefusal(f MarkdownFile) error {
	if len(f.Content) > MaxFileBytes {
		return failure(RefusalInputBound)
	}
	if !utf8.Valid(f.Content) {
		return failure(RefusalInvalidUTF8)
	}
	records, err := extract(f)
	if err != nil {
		return err
	}
	for _, r := range records {
		if err := validate(r.Record); err != nil {
			return err
		}
	}
	return nil
}
