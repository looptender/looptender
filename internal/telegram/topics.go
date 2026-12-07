package telegram

import (
	"context"
	"sort"
	"strings"
	"time"
)

const maxTopicNameRunes = 128

func TopicNameForLoop(loopName string) string {
	clean := RedactLoopName(strings.Join(strings.Fields(sanitizeInline(loopName)), " "))
	if clean == "" {
		return "loop"
	}
	return TruncateRunes(clean, maxTopicNameRunes)
}

func LookupLoopByThreadID(rec PairingRecord, threadID int64) (string, bool) {
	if !rec.TopicsEnabled || threadID <= 0 || len(rec.LoopTopics) == 0 {
		return "", false
	}
	var matched string
	for name, tid := range rec.LoopTopics {
		if tid == threadID && (matched == "" || name < matched) {
			matched = name
		}
	}
	return matched, matched != ""
}

type TopicSyncResult struct {
	Created  map[string]int64
	Existing map[string]int64
	Failed   map[string]error
	Skipped  bool
}

func EnsureLoopTopics(ctx context.Context, client *Client, dir string, rec PairingRecord, loopNames []string, now time.Time) (PairingRecord, TopicSyncResult, error) {
	res := TopicSyncResult{
		Created:  map[string]int64{},
		Existing: map[string]int64{},
		Failed:   map[string]error{},
	}
	if !rec.TopicsEnabled {
		res.Skipped = true
		return rec, res, nil
	}
	if rec.Validate() != nil || client == nil {
		return rec, res, ErrInvalidConfig
	}

	seen := map[string]bool{}
	var sorted []string
	for _, raw := range loopNames {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)

	updated := rec
	if updated.LoopTopics == nil {
		updated.LoopTopics = map[string]int64{}
	} else {
		copied := make(map[string]int64, len(updated.LoopTopics))
		for k, v := range updated.LoopTopics {
			copied[k] = v
		}
		updated.LoopTopics = copied
	}

	if now.IsZero() {
		now = time.Now().UTC()
	}

	for _, name := range sorted {
		if tid, ok := updated.LoopTopics[name]; ok && tid > 0 {
			res.Existing[name] = tid
			continue
		}
		if ctx.Err() != nil {
			res.Failed[name] = ctx.Err()
			break
		}
		topic, err := client.CreateForumTopic(ctx, updated.AllowedChatID, TopicNameForLoop(name))
		if err != nil {
			res.Failed[name] = err
			continue
		}
		updated.LoopTopics[name] = topic.MessageThreadID
		updated.UpdatedAt = now.UTC()
		if dir != "" {
			if err := SavePairing(dir, updated); err != nil {
				return rec, res, err
			}
		}
		res.Created[name] = topic.MessageThreadID
	}
	return updated, res, nil
}
