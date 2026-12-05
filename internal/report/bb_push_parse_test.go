package report

import (
	"github.com/looptender/looptender/internal/config"
	"strings"
	"testing"
)

const bbPushMetaFixture = `{"thread":{"id":"thr_example","projectId":"proj_example","environmentId":"env_example","archivedAt":null,"deletedAt":null},"environment":{"id":"env_example","projectId":"proj_example","hostId":"host_example"}}`
const bbPushLevelFixture = `{"threadId":"thr_example","own":"inherit","effective":"all","source":"global"}`

func bbPushPins() config.BBPushReport {
	return config.BBPushReport{Thread: "thr_example", Project: "proj_example", Environment: "env_example", Host: "host_example"}
}
func TestBBPushMetadataAndLevelStrictProjection(t *testing.T) {
	if !bbPushThreadMatches([]byte(bbPushMetaFixture), bbPushPins()) {
		t.Fatal("valid identity refused")
	}
	for _, key := range []string{"thr_example", "proj_example", "env_example", "host_example"} {
		if bbPushThreadMatches([]byte(strings.Replace(bbPushMetaFixture, key, "wrong", 1)), bbPushPins()) {
			t.Fatal(key)
		}
	}
	for _, raw := range []string{
		strings.Replace(bbPushMetaFixture, `"deletedAt":null`, `"deletedAt":1`, 1),
		strings.Replace(bbPushMetaFixture, `"archivedAt":null`, `"archivedAt":"yesterday"`, 1),
		strings.Replace(bbPushMetaFixture, `"hostId":`, `"hostId":"wrong","hostId":`, 1),
		strings.Replace(bbPushMetaFixture, `"thread":`, `"thread":null,"thread":`, 1),
		strings.Replace(bbPushMetaFixture, `"id":`, `"ID":`, 1),
		bbPushMetaFixture + `{}`, `null`, `{"ok":false}`, strings.Repeat("[", 66) + strings.Repeat("]", 66),
	} {
		if bbPushThreadMatches([]byte(raw), bbPushPins()) {
			t.Fatal("malformed identity accepted")
		}
	}
	for _, level := range []string{"all", "input-only", "muted"} {
		for _, source := range []string{"self", "parent", "ancestor", "global", "child-default"} {
			raw := strings.Replace(strings.Replace(bbPushLevelFixture, `"all"`, `"`+level+`"`, 1), `"global"`, `"`+source+`"`, 1)
			if got, ok := bbPushLevel([]byte(raw), "thr_example"); !ok || got != level {
				t.Fatal(raw)
			}
		}
	}
	for _, raw := range []string{`null`, strings.Replace(bbPushLevelFixture, `"threadId":`, `"ThreadId":`, 1), bbPushLevelFixture + `{}`, strings.Replace(bbPushLevelFixture, `"all"`, `"inherit"`, 1), strings.Replace(bbPushLevelFixture, `"source":"global"`, `"source":"future"`, 1), strings.Replace(bbPushLevelFixture, `"effective":`, `"effective":"muted","effective":`, 1), strings.Replace(bbPushLevelFixture, `"own":"inherit",`, "", 1), strings.Replace(bbPushLevelFixture, `"threadId":`, `"unknown":1,"threadId":`, 1)} {
		if _, ok := bbPushLevel([]byte(raw), "thr_example"); ok {
			t.Fatal("malformed level accepted", raw)
		}
	}
}
