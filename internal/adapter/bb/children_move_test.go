package bb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
)

func TestListChildrenReadsIDsAndArchivedOnly(t *testing.T) {
	var many []string
	for i := 0; i < 250; i++ {
		many = append(many, fmt.Sprintf(`{"id":"thr_c%03d","archivedAt":1}`, i))
	}
	big := "[" + strings.Join(append(many, `{"id":"thr_live"}`), ",") + "]"
	huge := "[" + strings.TrimSuffix(strings.Repeat(`{"id":"thr_x"},`, MaxListedChildren+1), ",") + "]"
	for _, tc := range []struct {
		name, out string
		fail      bool
		want      []ListedChild
		wantErr   bool
	}{
		{"none", `[]`, false, []ListedChild{}, false},
		{"archived and deleted marked", `[{"id":"thr_a"},{"id":"thr_b","archivedAt":1},{"id":"thr_c","deletedAt":2},{"id":"thr_a"}]`, false,
			[]ListedChild{{ID: "thr_a"}, {ID: "thr_b", Archived: true}, {ID: "thr_c", Archived: true}}, false},
		{"status preserved", `[{"id":"thr_a","status":"idle"},{"id":"thr_b","status":"error"},{"id":"thr_c","status":"active"}]`, false,
			[]ListedChild{{ID: "thr_a", Status: "idle"}, {ID: "thr_b", Status: "error"}, {ID: "thr_c", Status: "active"}}, false},
		{"the parent itself is not a child", `[{"id":"thr_parent"}]`, false, nil, true},
		{"unusable id", `[{"id":"--all"}]`, false, nil, true},
		{"null is not an empty listing", `null`, false, nil, true},
		{"too large to read", huge, false, nil, true},
		{"many archived", big, false, nil, false},
		{"error envelope", `{"ok":false,"error":{"code":"thread_not_found"}}`, true, nil, true},
		{"command failure", `[]`, true, nil, true},
	} {
		a, _ := newFake(`{}`, `[]`, false)
		a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
			if stdin != "" || !reflect.DeepEqual(args, []string{"thread", "list", "--parent-thread", "thr_parent", "--include-hidden", "--json"}) {
				t.Fatalf("unexpected command %v", args)
			}
			if tc.fail {
				return []byte(tc.out), errors.New("exit 1")
			}
			return []byte(tc.out), nil
		}
		got, err := a.ListChildren(context.Background(), "thr_parent")
		if tc.name == "many archived" {
			if err != nil || len(got) != 251 || got[250] != (ListedChild{ID: "thr_live"}) {
				t.Errorf("%s: %d %v", tc.name, len(got), err)
			}
			continue
		}
		if (err != nil) != tc.wantErr || (!tc.wantErr && !reflect.DeepEqual(got, tc.want)) {
			t.Errorf("%s: %v %v", tc.name, got, err)
		}
	}
}

func TestSetParentChangesOnlyTheParent(t *testing.T) {
	var ran [][]string
	a, _ := newFake(`{}`, `[]`, false)
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		ran = append(ran, args)
		return []byte(`{"ok":true}`), nil
	}
	if err := a.SetParent(context.Background(), "thr_child", "thr_new"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran, [][]string{{"thread", "update", "thr_child", "--parent-thread", "thr_new", "--json"}}) {
		t.Fatalf("%v", ran)
	}
	a.run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"ok":false,"error":{"code":"thread_not_found"}}`), errors.New("exit 1")
	}
	if err := a.SetParent(context.Background(), "thr_child", "thr_new"); err == nil || !strings.Contains(err.Error(), "thread_not_found") {
		t.Fatal(err)
	}
	a.run = func(context.Context, string, ...string) ([]byte, error) { t.Fatal("ran bb"); return nil, nil }
	for _, bad := range [][2]string{{"thr_a", "thr_a"}, {"--all", "thr_b"}, {"thr_a", ""}} {
		if err := a.SetParent(context.Background(), bad[0], bad[1]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestSpawnPassesTheParentAndInfoOfReadsTheProvider(t *testing.T) {
	var ran [][]string
	a, _ := newFake(`{}`, `[]`, false)
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		ran = append(ran, args)
		if args[1] == "show" {
			return []byte(`{"thread":{"id":"thr_lane","projectId":"proj_example","environmentId":"env_example","providerId":"claude-code","title":"PRIVATE"}}`), nil
		}
		return []byte(`{"id":"thr_new","status":"active","projectId":"proj_example","environmentId":"env_example"}`), nil
	}
	if _, err := a.Spawn(context.Background(), SpawnRequest{Place: Place{Project: "proj_example", Environment: "env_example"}, Provider: "codex", Permission: "accept-edits", Title: "t", Prompt: "p", Parent: "thr_coordinator"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ran[0], " "); !strings.HasSuffix(got, "--parent-thread thr_coordinator") {
		t.Fatal(got)
	}
	info, err := a.InfoOf(context.Background(), "thr_lane")
	if err != nil || info.Provider != "claude-code" || info.Project != "proj_example" {
		t.Fatal(info, err)
	}
	if _, err := a.Spawn(context.Background(), SpawnRequest{Place: Place{Project: "proj_example", Environment: "env_example"}, Provider: "codex", Permission: "accept-edits", Title: "t", Prompt: "p", Parent: "--all"}); !errors.Is(err, ErrSpawnRefused) {
		t.Fatal(err)
	}
}

func TestListChildrenReadsActivityAndAsksPastAFullPage(t *testing.T) {
	row := func(i int) string { return fmt.Sprintf(`{"id":"thr_c%03d","status":"idle","queuedWork":"none"}`, i) }
	var page []string
	for i := range childPageSize {
		page = append(page, row(i))
	}
	more := append(page[:childPageSize:childPageSize], `{"id":"thr_old","status":"idle","queuedWork":"waiting","statusChangedAt":1795000000000,"updatedAt":1795009000000,"activity":{"activeBackgroundCommandCount":1}}`)
	var calls []string
	c := Children{Run: func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(calls) == 1 {
			return []byte("[" + strings.Join(page, ",") + "]"), nil
		}
		return []byte("[" + strings.Join(more, ",") + "]"), nil
	}}
	got, err := c.ListChildren(context.Background(), "thr_parent")
	want := ListedChild{ID: "thr_old", Status: "idle", Queued: true, Busy: true, ActiveAt: time.UnixMilli(1795000000000).UTC()}
	if err != nil || len(got) != childPageSize+1 || got[childPageSize] != want || got[0].Queued || got[0].Busy {
		t.Fatalf("%d %v %+v", len(got), err, got[len(got)-1])
	}
	if len(calls) != 2 || calls[1] != "thread list --parent-thread thr_parent --include-hidden --limit 5000 --json" {
		t.Fatalf("%v", calls)
	}
}

func TestListChildrenKeepsTheFirstPageWhenTheWholeListCannotBeRead(t *testing.T) {
	var page []string
	for i := range childPageSize {
		page = append(page, fmt.Sprintf(`{"id":"thr_c%03d","status":"idle"}`, i))
	}
	first := "[" + strings.Join(page, ",") + "]"
	for name, second := range map[string]func() ([]byte, error){
		"over the output limit": func() ([]byte, error) { return nil, errors.New("diagnostic output limit exceeded") },
		"an older BB": func() ([]byte, error) {
			return []byte(`{"ok":false,"error":{"code":"invalid_limit"}}`), errors.New("exit status 1")
		},
		"unreadable": func() ([]byte, error) { return []byte(`null`), nil },
	} {
		calls := 0
		c := Children{Run: func(context.Context, ...string) ([]byte, error) {
			if calls++; calls == 1 {
				return []byte(first), nil
			}
			return second()
		}}
		if got, err := c.ListChildren(context.Background(), "thr_parent"); err != nil || len(got) != childPageSize || calls != 2 {
			t.Errorf("%s: %d %v after %d calls", name, len(got), err, calls)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	c := Children{Run: func(context.Context, ...string) ([]byte, error) {
		if calls++; calls == 1 {
			return []byte(first), nil
		}
		cancel()
		return nil, ctx.Err()
	}}
	if _, err := c.ListChildren(ctx, "thr_parent"); err == nil {
		t.Error("a cancelled listing was taken as read")
	}
}

func TestALaneIsMovedWithItsNotificationsOffAndPutBack(t *testing.T) {
	var ran []string
	out, fails := `{"ok":true}`, false
	a, _ := newFake(`{}`, `[]`, false)
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		ran = append(ran, strings.Join(args, " "))
		if fails {
			return []byte(out), errors.New("exit 1")
		}
		return []byte(out), nil
	}
	ctx := context.Background()
	if err := errors.Join(a.SetParentQuietly(ctx, "thr_lane", "thr_new"), a.SetNotices(ctx, "thr_lane", "auto")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ran, "|"); got != "thread update thr_lane --parent-thread thr_new --parent-notifications off --json|thread update thr_lane --parent-notifications auto --json" {
		t.Fatal(got)
	}
	ran = nil
	if a.SetNotices(ctx, "thr_lane", "off") == nil || a.SetNotices(ctx, "--all", "auto") == nil || a.SetParentQuietly(ctx, "thr_lane", "thr_lane") == nil || len(ran) != 0 {
		t.Fatalf("accepted: %v", ran)
	}
	out = `{"thread":{"id":"thr_lane","status":"idle","parentNotifications":"off","title":"PRIVATE"}}`
	if c, gone, err := a.ReadChild(ctx, "thr_lane"); err != nil || gone || c != (ListedChild{ID: "thr_lane", Status: "idle", Notices: "off"}) {
		t.Fatalf("%+v %v %v", c, gone, err)
	}
	if _, gone, err := a.ReadChild(ctx, "thr_other"); err == nil || gone {
		t.Fatal("another thread's answer was used")
	}
	out, fails = `{"ok":false,"error":{"code":"thread_not_found"}}`, true
	if _, gone, err := a.ReadChild(ctx, "thr_lane"); err != nil || !gone {
		t.Fatalf("%v %v", gone, err)
	}
	out = ``
	if _, gone, err := a.ReadChild(ctx, "thr_lane"); err == nil || gone {
		t.Fatal("no answer was read as a missing thread")
	}
	out, fails = `[{"id":"thr_lane","status":"active","parentNotifications":"auto"}]`, false
	if l, err := a.ListChildren(ctx, "thr_parent"); err != nil || len(l) != 1 || l[0].Notices != "auto" {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestABriefToABusyThreadIsReadAsSent(t *testing.T) {
	a, _ := newFake(`{}`, `[]`, false)
	var ran []string
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		ran = append(ran, strings.Join(args, " ")+" < "+stdin)
		return []byte(`{"threadId":"thr_x","ok":true,"delivery":"sent","messageSequence":49,"mode":"auto"}`), nil
	}
	if err := a.Send(context.Background(), "example brief", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || !strings.Contains(ran[0], "--message-file - --mode auto --json < example brief") {
		t.Fatal(ran)
	}
	a.run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"ok":false,"error":{"code":"thread_not_found"}}`), errors.New("exit 1")
	}
	if err := a.Send(context.Background(), "example brief", adapter.ModeAuto); err == nil || errors.Is(err, adapter.ErrSendUnconfirmed) {
		t.Fatal(err)
	}
}
