package cortexrecords

import (
	"bytes"
	"encoding/json"
	"io"
)

const (
	// RefusalStageOrder refuses a feedback record whose predecessor exists but
	// is not the stage this one must follow (an evaluation of an observation,
	// a disposition of a proposal, a proposal of a proposal).
	RefusalStageOrder RefusalCode = "feedback_stage_out_of_order"
	// RefusalAppendNotRecognized refuses an append whose block the reader would
	// not see, for example after an unclosed ordinary fence in the target file.
	RefusalAppendNotRecognized RefusalCode = "append_not_recognized"
)

type AppendResult struct {
	Content []byte
	Item    FeedbackItem
}

func AppendFeedback(files []MarkdownFile, target int, record []byte) (AppendResult, error) {
	if target < 0 || target >= len(files) {
		return AppendResult{}, failure(RefusalInvalidPath)
	}
	before, err := Evaluate(files)
	if err != nil {
		return AppendResult{}, err
	}
	if len(record) > MaxBlockBytes {
		return AppendResult{}, failure(RefusalInputBound)
	}
	dec := json.NewDecoder(bytes.NewReader(record))
	dec.UseNumber()
	val, err := decodeStrictValue(dec, 0, "record", 1)
	if err != nil {
		return AppendResult{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return AppendResult{}, failure(RefusalTrailingData)
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return AppendResult{}, failure(RefusalMalformedJSON)
	}
	if sv, ok := parseStrictInt(obj["schemaVersion"]); !ok || sv != FeedbackSchemaVersion {
		return AppendResult{}, failure(RefusalFeedback)
	}
	fb, ok := obj["feedback"].(map[string]any)
	if !ok {
		return AppendResult{}, failure(RefusalFeedback)
	}
	id, _ := obj["id"].(string)
	stage, _ := fb["stage"].(string)
	items := map[string]FeedbackItem{}
	for _, item := range before.Feedback {
		items[item.ID] = item
	}
	ids := map[string]bool{}
	for _, r := range before.Records {
		ids[r.ID] = true
	}
	if ids[id] {
		return AppendResult{}, recordFailure(RefusalDuplicateID, id)
	}
	predecessor := func(key, want string) (FeedbackItem, error) {
		ref, ok := fb[key].(string)
		if !ok {
			return FeedbackItem{}, recordFailure(RefusalFeedback, id)
		}
		item, ok := items[ref]
		if !ok {
			if ids[ref] {
				return FeedbackItem{}, recordFailure(RefusalStageOrder, id)
			}
			return FeedbackItem{}, recordFailure(RefusalDanglingReference, id)
		}
		if item.Stage != want {
			return FeedbackItem{}, recordFailure(RefusalStageOrder, id)
		}
		return item, nil
	}
	switch stage {
	case "observation":
	case "proposal":
		if _, err := predecessor("observationId", "observation"); err != nil {
			return AppendResult{}, err
		}
		if srcs, ok := fb["sourceIds"].([]any); ok {
			for _, s := range srcs {
				ref, _ := s.(string)
				if !ids[ref] {
					return AppendResult{}, recordFailure(RefusalDanglingReference, id)
				}
				if _, isFeedback := items[ref]; isFeedback {
					return AppendResult{}, recordFailure(RefusalStageOrder, id)
				}
			}
		}
	case "evaluation":
		p, err := predecessor("proposalId", "proposal")
		if err != nil {
			return AppendResult{}, err
		}
		if _, ok := fb["proposalBinding"]; !ok {
			fb["proposalBinding"] = p.Binding
		}
	case "disposition":
		ev, err := predecessor("evaluationId", "evaluation")
		if err != nil {
			return AppendResult{}, err
		}
		if _, ok := fb["evaluationBinding"]; !ok {
			fb["evaluationBinding"] = ev.Binding
		}
	default:
		return AppendResult{}, recordFailure(RefusalFeedback, id)
	}
	completed, err := json.Marshal(obj)
	if err != nil {
		return AppendResult{}, failure(RefusalFeedback)
	}
	rec, err := decodeStrictRecord(completed, "record", 1)
	if err != nil {
		return AppendResult{}, err
	}
	if err := validate(rec); err != nil {
		return AppendResult{}, err
	}
	block, err := appendRecordBlock(files[target].Content, rec)
	if err != nil {
		return AppendResult{}, failure(RefusalFeedback)
	}
	content := bytes.NewBuffer(block)
	next := append([]MarkdownFile{}, files...)
	next[target] = MarkdownFile{RelativePath: files[target].RelativePath, Content: content.Bytes()}
	after, err := Evaluate(next)
	if err != nil {
		return AppendResult{}, err
	}
	if len(after.Records) != len(before.Records)+1 {
		return AppendResult{}, recordFailure(RefusalAppendNotRecognized, rec.ID)
	}
	for _, item := range after.Feedback {
		if item.ID == rec.ID {
			return AppendResult{Content: content.Bytes(), Item: item}, nil
		}
	}
	return AppendResult{}, recordFailure(RefusalAppendNotRecognized, rec.ID)
}
