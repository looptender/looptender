package outcome

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxBytes bounds every evidence input read by the command layer.
const MaxBytes = 256 << 10

// MaxVerifications bounds the records read from one verification file.
const MaxVerifications = 200

// Query is the single read-only GraphQL query for one pull request.
const Query = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){number state isDraft headRefOid mergeCommit{oid} latestReviews(first:100){totalCount nodes{state commit{oid}}} reviewThreads(first:100){totalCount nodes{isResolved}} commits(last:1){nodes{commit{oid statusCheckRollup{contexts(first:100){totalCount nodes{__typename ... on CheckRun{name status conclusion} ... on StatusContext{context state}}}}}}}}}}`

type oid struct {
	OID string `json:"oid"`
}

type ghResponse struct {
	Data *struct {
		Repository *struct {
			PullRequest *struct {
				Number        int    `json:"number"`
				State         string `json:"state"`
				IsDraft       bool   `json:"isDraft"`
				HeadRefOid    string `json:"headRefOid"`
				MergeCommit   *oid   `json:"mergeCommit"`
				LatestReviews *struct {
					TotalCount int `json:"totalCount"`
					Nodes      []struct {
						State  string `json:"state"`
						Commit *oid   `json:"commit"`
					} `json:"nodes"`
				} `json:"latestReviews"`
				ReviewThreads *struct {
					TotalCount int `json:"totalCount"`
					Nodes      []struct {
						IsResolved bool `json:"isResolved"`
					} `json:"nodes"`
				} `json:"reviewThreads"`
				Commits *struct {
					Nodes []struct {
						Commit struct {
							OID    string `json:"oid"`
							Rollup *struct {
								Contexts *struct {
									TotalCount int `json:"totalCount"`
									Nodes      []struct {
										Type       string `json:"__typename"`
										Name       string `json:"name"`
										Status     string `json:"status"`
										Conclusion string `json:"conclusion"`
										Context    string `json:"context"`
										State      string `json:"state"`
									} `json:"nodes"`
								} `json:"contexts"`
							} `json:"statusCheckRollup"`
						} `json:"commit"`
					} `json:"nodes"`
				} `json:"commits"`
			} `json:"pullRequest"`
		} `json:"repository"`
	} `json:"data"`
	Errors json.RawMessage `json:"errors"`
}

var ErrGitHub = errors.New("github response unusable")

// DecodePR reads the response to Query. Anything it cannot place is an
// error, never an empty all-clear; partial lists mark their stage incomplete.
func DecodePR(raw []byte, number int) (*PR, error) {
	if len(raw) > MaxBytes {
		return nil, ErrGitHub
	}
	var g ghResponse
	if json.Unmarshal(raw, &g) != nil {
		return nil, ErrGitHub
	}
	if e := strings.TrimSpace(string(g.Errors)); e != "" && e != "null" && e != "[]" {
		return nil, ErrGitHub
	}
	if g.Data == nil || g.Data.Repository == nil || g.Data.Repository.PullRequest == nil {
		return nil, ErrGitHub
	}
	q := g.Data.Repository.PullRequest
	if q.Number != number {
		return nil, ErrGitHub
	}
	p := &PR{Number: q.Number, State: q.State, Draft: q.IsDraft, Head: q.HeadRefOid}
	if q.MergeCommit != nil {
		p.MergeCommit = q.MergeCommit.OID
	}
	if lr := q.LatestReviews; lr != nil && lr.Nodes != nil {
		p.ReviewsComplete = lr.TotalCount == len(lr.Nodes)
		for _, n := range lr.Nodes {
			r := Review{State: n.State}
			if n.Commit != nil {
				r.Commit = n.Commit.OID
			}
			p.Reviews = append(p.Reviews, r)
		}
	}
	if rt := q.ReviewThreads; rt != nil && rt.Nodes != nil {
		p.ThreadsComplete = rt.TotalCount == len(rt.Nodes)
		for _, n := range rt.Nodes {
			if !n.IsResolved {
				p.OpenThreads++
			}
		}
	}
	if q.Commits != nil && len(q.Commits.Nodes) == 1 {
		c := q.Commits.Nodes[0].Commit
		p.ChecksCommit = c.OID
		switch {
		case c.Rollup == nil:
			// No checks or statuses at all on this commit.
			p.ChecksComplete = true
		case c.Rollup.Contexts != nil && c.Rollup.Contexts.Nodes != nil:
			ctx := c.Rollup.Contexts
			p.ChecksComplete = ctx.TotalCount == len(ctx.Nodes)
			for _, n := range ctx.Nodes {
				switch n.Type {
				case "CheckRun":
					p.Checks = append(p.Checks, Check{Name: n.Name, Result: checkRun(n.Status, n.Conclusion)})
				case "StatusContext":
					p.Checks = append(p.Checks, Check{Name: n.Context, Result: statusContext(n.State)})
				default:
					p.ChecksComplete = false
				}
			}
		}
	}
	return p, nil
}

func checkRun(status, conclusion string) string {
	if status != "COMPLETED" {
		return CheckRunning
	}
	switch conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return CheckPassed
	case "CANCELLED":
		return CheckCancelled
	}
	return CheckFailed
}

func statusContext(state string) string {
	switch state {
	case "SUCCESS":
		return CheckPassed
	case "PENDING", "EXPECTED":
		return CheckRunning
	}
	return CheckFailed
}

var (
	logTimeRE   = regexp.MustCompile(`^\s*(?:-\s+)?(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(?::\d{2})?(?:Z| ?[+-]\d{2}:\d{2})?)`)
	logCommitRE = regexp.MustCompile("commit `?([0-9a-f]{40})`?")
)

// ParseInstall reads an install directory's evidence: the target of its
// install pointer (a `current` link or the text of a current.txt, naming
// builds/<commit prefix>) and, optionally, its switch log. The switch log is
// a plain record kept by whoever installs; a line that names a switch to the
// pointed build and carries a full `commit <sha>` supplies the full commit
// and the time of that switch. Lines it cannot read are skipped.
func ParseInstall(pointer string, switchLog []byte) Install {
	pointer = strings.TrimSpace(pointer)
	base := path.Base(strings.TrimRight(strings.ReplaceAll(pointer, "\\", "/"), "/"))
	if pointer == "" || strings.ContainsAny(pointer, "\n\r") || !CommitPrefix(base) {
		return Install{Problem: "install pointer unreadable"}
	}
	in := Install{Pointer: "builds/" + base, Commit: base, ContainsMerge: NotChecked}
	// The build name must end where the pointer's does, so builds/<base>5
	// is another build.
	pointed := regexp.MustCompile(`builds/` + base + `(?:[^0-9a-f]|$)`)
	if len(switchLog) > MaxBytes || !utf8.Valid(switchLog) {
		return in
	}
	sc := bufio.NewScanner(bytes.NewReader(switchLog))
	sc.Buffer(make([]byte, 0, 64<<10), MaxBytes)
	for sc.Scan() {
		line := sc.Text()
		i := strings.LastIndex(line, "->")
		if i < 0 || !pointed.MatchString(line[i:]) {
			continue
		}
		m := logCommitRE.FindStringSubmatch(line[i:])
		if m == nil || !strings.HasPrefix(m[1], base) {
			continue
		}
		// The latest line wins: a build switched to twice was installed
		// at the later time.
		in.Commit = m[1]
		in.Since = time.Time{}
		if t := logTimeRE.FindStringSubmatch(line); t != nil {
			in.Since = parseLogTime(t[1])
		}
	}
	return in
}

func parseLogTime(s string) time.Time {
	s = strings.Replace(s, " +", "+", 1)
	s = strings.Replace(s, " -", "-", 1)
	for _, f := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04Z07:00", "2006-01-02 15:04Z07:00"} {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

var ErrVerification = errors.New("verification file unusable")

// DecodeVerifications reads a verification file: {"records":[...]}, each
// with a commit, a result of pass or fail, an RFC 3339 time and a short scope.
// One bad record makes the whole file unusable rather than silently dropped.
func DecodeVerifications(raw []byte) ([]Verification, error) {
	if len(raw) > MaxBytes {
		return nil, ErrVerification
	}
	var f struct {
		Records []Verification `json:"records"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || f.Records == nil || len(f.Records) > MaxVerifications {
		return nil, ErrVerification
	}
	for _, v := range f.Records {
		if !CommitPrefix(v.Commit) || (v.Result != "pass" && v.Result != "fail") || v.At.IsZero() || v.Scope == "" || len(v.Scope) > 200 || !utf8.ValidString(v.Scope) || strings.ContainsAny(v.Scope, "\n\r\t") {
			return nil, ErrVerification
		}
	}
	return f.Records, nil
}
