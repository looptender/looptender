package away

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	QueueName        = "queue.jsonl"
	QuestionsDir     = "questions"
	MaxQuestions     = 50
	MaxQuestionBytes = 8 << 10
	KeepQuestionsFor = 30 * 24 * time.Hour
)

var (
	ErrNotCovered   = errors.New("no away state covers this loop")
	ErrQuestionCap  = fmt.Errorf("this absence already has %d questions queued", MaxQuestions)
	ErrQueueDamaged = errors.New("part of the question queue cannot be read")
	ErrQuestionSize = fmt.Errorf("a question is 1 to %d bytes", MaxQuestionBytes)
)

var questionPattern = regexp.MustCompile(`^q-[0-9a-f]{12}$`)

type Asker struct {
	Loop       string
	Key        string
	ProjectKey string
}

type Question struct {
	ID       string    `json:"id"`
	Question string    `json:"question"`
	Loop     string    `json:"loop"`
	Key      string    `json:"key"`
	At       time.Time `json:"at"`
	Digest   string    `json:"digest"`
	Bytes    int       `json:"bytes"`
}

func (q Question) valid() bool {
	return ValidID(q.ID) && questionPattern.MatchString(q.Question) && config.ValidLoopName(q.Loop) && keyPattern.MatchString(q.Key) && !q.At.IsZero() && q.Digest != "" && q.Bytes > 0 && q.Bytes <= MaxQuestionBytes
}

func QuestionDigest(text []byte) string {
	sum := sha256.Sum256(text)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func QuestionPath(dir string, q Question) string {
	return filepath.Join(dir, QuestionsDir, q.ID+"_"+q.Question+".txt")
}

func Ask(dir string, from Asker, text string, now time.Time) (Question, bool, error) {
	if text == "" || len(text) > MaxQuestionBytes {
		return Question{}, false, ErrQuestionSize
	}
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Question{}, false, ErrNotCovered
		}
		return Question{}, false, err
	}
	l, err := acquire(dir)
	if err != nil {
		return Question{}, false, err
	}
	defer l.Release()
	cur, err := Load(dir)
	if err != nil {
		return Question{}, false, err
	}
	if cur == nil || !cur.Standing(now) || !cur.InScope(from.ProjectKey, from.Loop) {
		return Question{}, false, ErrNotCovered
	}
	digest := QuestionDigest([]byte(text))
	sum := sha256.Sum256([]byte(cur.ID + "\x00" + from.Key + "\x00" + digest))
	q := Question{ID: cur.ID, Question: "q-" + hex.EncodeToString(sum[:6]), Loop: from.Loop, Key: from.Key, At: now, Digest: digest, Bytes: len(text)}
	if !q.valid() {
		return Question{}, false, errors.New("refusing to record an invalid question")
	}
	queued, err := Questions(dir, cur.ID)
	if err != nil && !errors.Is(err, ErrQueueDamaged) {
		return Question{}, false, err
	}
	for _, old := range queued {
		if old.Question == q.Question {
			return old, true, nil
		}
	}
	if len(queued) >= MaxQuestions {
		return Question{}, false, ErrQuestionCap
	}
	if err := checkDir(filepath.Join(dir, QuestionsDir), true); err != nil {
		return Question{}, false, err
	}
	pruneQuestions(dir, cur.ID, now)
	if err := snapshot.WriteFileAtomic(QuestionPath(dir, q), []byte(text), 0o600, true); err != nil {
		return Question{}, false, err
	}
	b, err := json.Marshal(q)
	if err != nil {
		return Question{}, false, err
	}
	if err := snapshot.AppendLineSync(filepath.Join(dir, QueueName), append(b, '\n'), 0o600); err != nil {
		return Question{}, false, err
	}
	return q, false, nil
}

func Questions(dir, id string) ([]Question, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	data, err := readTail(filepath.Join(dir, QueueName))
	if data == nil || err != nil {
		return nil, err
	}
	var out []Question
	seen, damaged := map[string]bool{}, false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), maxBytes)
	for sc.Scan() {
		var q Question
		if json.Unmarshal(sc.Bytes(), &q) != nil || !q.valid() {
			damaged = damaged || bytes.Contains(sc.Bytes(), []byte(id))
			continue
		}
		if q.ID != id || seen[q.Question] {
			continue
		}
		seen[q.Question] = true
		out = append(out, q)
	}
	if len(out) > MaxQuestions {
		out = out[:MaxQuestions]
	}
	if err := sc.Err(); err != nil {
		return out, err
	}
	if damaged {
		return out, ErrQueueDamaged
	}
	return out, nil
}

func pruneQuestions(dir, current string, now time.Time) {
	entries, err := os.ReadDir(filepath.Join(dir, QuestionsDir))
	if err != nil {
		return
	}
	all, err := History(dir, 0)
	if err != nil {
		return
	}
	keep := map[string]bool{current: true}
	for _, r := range all {
		if now.Sub(r.ChangedAt) < KeepQuestionsFor {
			keep[r.ID] = true
		}
	}
	for _, e := range entries {
		id, _, ok := strings.Cut(e.Name(), "_")
		if ok && ValidID(id) && !keep[id] && e.Type().IsRegular() {
			_ = os.Remove(filepath.Join(dir, QuestionsDir, e.Name()))
		}
	}
}
