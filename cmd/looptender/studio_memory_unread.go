package main

import (
	"errors"
	"fmt"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const (
	studioMemoryScanIncomplete = "memory_scan_incomplete"
	studioMemoryByteLimit      = "byte_limit"
	studioMemoryMaxUnreadName  = 120
	studioMemoryLeftOut        = "Decisions, due items, search and the record count leave out all of this project's records, because an unread record could replace one of them."
)

var studioRefusalWords = map[cortexrecords.RefusalCode]string{
	cortexrecords.RefusalInputBound:            "there are more or larger record files, blocks or lists than are read together",
	cortexrecords.RefusalRecordBound:           "there are more records than are read together",
	cortexrecords.RefusalInvalidUTF8:           "the text is not valid UTF-8",
	cortexrecords.RefusalInvalidPath:           "a file name cannot be used",
	cortexrecords.RefusalMalformedFence:        "a record block is not opened or closed correctly",
	cortexrecords.RefusalMalformedJSON:         "a record is not valid JSON",
	cortexrecords.RefusalDuplicateKey:          "a record has the same field twice",
	cortexrecords.RefusalUnknownField:          "a record has a field this build does not know; a newer Looptender may read it",
	cortexrecords.RefusalJSONDepth:             "a record is nested too deeply",
	cortexrecords.RefusalTrailingData:          "a record block holds more than one record",
	cortexrecords.RefusalUnsupportedSchema:     "a record uses a record version this build does not read; a newer Looptender may read it",
	cortexrecords.RefusalInvalidScope:          "a record refers to a record in another scope",
	cortexrecords.RefusalInvalidField:          "a record has a missing or invalid value",
	cortexrecords.RefusalMissingVerbatim:       "a decision lacks the person's words",
	cortexrecords.RefusalDuplicateID:           "two records have the same id",
	cortexrecords.RefusalSelfReference:         "a record refers to itself",
	cortexrecords.RefusalDuplicateReference:    "a record names the same record twice",
	cortexrecords.RefusalDanglingReference:     "a record refers to one that is missing, or is superseded with no successor",
	cortexrecords.RefusalSupersessionCycle:     "records replace each other in a circle",
	cortexrecords.RefusalAmbiguousSupersession: "two records replace the same one without a declared conflict",
	cortexrecords.RefusalFeedback:              "a feedback record is not valid",
	cortexrecords.RefusalFeedbackBinding:       "a feedback record refers to an older version of another record",
}

type studioMemoryUnread struct {
	Code           string `json:"code"`
	Project        string `json:"project"`
	Files          int    `json:"files,omitempty"`
	RefusedFiles   int    `json:"refusedFiles,omitempty"`
	File           string `json:"file,omitempty"`
	RecordsLeftOut bool   `json:"recordsLeftOut"`
	Text           string `json:"text"`
}

type studioMemoryRecallDoc struct {
	studio.MemoryRecall
	Unread []studioMemoryUnread `json:"unread,omitempty"`
}

type studioMemoryDecisionsDoc struct {
	studio.MemoryDecisions
	Unread []studioMemoryUnread `json:"unread,omitempty"`
}

type studioMemoryFiles struct {
	searched     []cortexrecall.File
	largeRecords []cortexrecall.File
	largeNotes   int
	unread       int
	fileLimit    bool
}

func acquireStudioMemory(root string) (studioMemoryFiles, error) {
	var out studioMemoryFiles
	seen, searchedBytes, largeBytes := 0, 0, 0
	skipped, err := walkCortexMarkdown(root, func(p, rel string) error {
		if seen++; seen > cortexrecall.MaxFiles {
			out.fileLimit = true
			return errStopCortexWalk
		}
		data, err := readCortexRecordFile(p, cortexrecords.MaxFileBytes)
		if err != nil {
			out.unread++
			return nil
		}
		f := cortexrecall.File{Path: rel, Content: data}
		switch {
		case len(data) <= cortexrecall.MaxFileBytes && searchedBytes+len(data) <= cortexrecall.MaxTotalBytes:
			searchedBytes += len(data)
			out.searched = append(out.searched, f)
		case !cortexrecords.HasRecordFence(data):
			out.largeNotes++
		case largeBytes+len(data) > cortexrecords.MaxTotalBytes:
			out.unread++
		default:
			largeBytes += len(data)
			out.largeRecords = append(out.largeRecords, f)
		}
		return nil
	})
	out.unread += skipped
	return out, err
}

func studioPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (s *studioMemoryStore) recordsLeftOut() (studioMemoryUnread, bool) {
	u := studioMemoryUnread{Project: s.name, RecordsLeftOut: true}
	switch {
	case s.evalErr != nil:
		var refusal *cortexrecords.RefusalError
		if !errors.As(s.evalErr, &refusal) {
			refusal = &cortexrecords.RefusalError{Code: "records_refused"}
		}
		words := studioRefusalWords[refusal.Code]
		if words == "" {
			words = "the records do not pass the record checks"
		}
		u.Code, u.Files = string(refusal.Code), len(s.recFiles)
		for _, f := range cortexrecords.RefusedFiles(s.recFiles) {
			if f.Code != refusal.Code {
				continue
			}
			if u.RefusedFiles++; u.File == "" {
				u.File = f.RelativePath
			}
		}
		files := studioPlural(u.Files, "record file", "record files")
		if u.RefusedFiles == 0 {
			u.Text = fmt.Sprintf("Records in %s are not shown: its %s cannot be read as one set (%s: %s). %s", s.name, files, u.Code, words, studioMemoryLeftOut)
			break
		}
		where := fmt.Sprintf("%q", studioClip(u.File, studioMemoryMaxUnreadName))
		if u.RefusedFiles > 1 {
			where = "first " + where
		}
		u.Text = fmt.Sprintf("Records in %s are not shown: %d of its %s cannot be read, %s (%s: %s). %s", s.name, u.RefusedFiles, files, where, u.Code, words, studioMemoryLeftOut)
	case s.fileLimit:
		u.Code = studioMemoryScanIncomplete
		u.Text = fmt.Sprintf("Records in %s are not shown: it has more than %d memory files, and the rest were not read (%s). %s", s.name, cortexrecall.MaxFiles, u.Code, studioMemoryLeftOut)
	case s.unreadFiles > 0:
		u.Code, u.Files = studioMemoryScanIncomplete, s.unreadFiles
		u.Text = fmt.Sprintf("Records in %s are not shown: %s could not be read (%s). %s", s.name, studioPlural(u.Files, "memory file or folder", "memory files or folders"), u.Code, studioMemoryLeftOut)
	default:
		return studioMemoryUnread{}, false
	}
	return u, true
}

func (s *studioMemoryStore) unreadError(otherwise error) error {
	if u, ok := s.recordsLeftOut(); ok {
		return studioMemoryError(u.Text)
	}
	return otherwise
}

func (s *studioMemoryStore) unread() []studioMemoryUnread {
	if u, ok := s.recordsLeftOut(); ok {
		return []studioMemoryUnread{u}
	}
	return nil
}

func (s *studioMemoryStore) unreadWithLarge(files int, effect string) []studioMemoryUnread {
	out := s.unread()
	if files == 0 {
		return out
	}
	return append(out, studioMemoryUnread{Code: studioMemoryByteLimit, Project: s.name, Files: files,
		Text: fmt.Sprintf("%s in %s %s (%s: larger than search reads).", studioPlural(files, "memory file", "memory files"), s.name, effect, studioMemoryByteLimit)})
}

func (s *studioMemoryStore) unreadForSearch() []studioMemoryUnread {
	return s.unreadWithLarge(s.largeNotes+s.largeRecords, "not searched")
}

func (s *studioMemoryStore) unreadForIndex() []studioMemoryUnread {
	return s.unreadWithLarge(s.largeNotes, "not counted or listed")
}
