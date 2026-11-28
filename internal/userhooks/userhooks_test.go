package userhooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func event(typ tmt.EventType, data map[string]any) tmt.Event {
	return tmt.Event{V: 1, Seq: 7, Type: typ, Topic: "work-login", Parent: "work-root", Source: "cli", Data: data}
}

func TestRuleMatches(t *testing.T) {
	blocked := event(tmt.EventStatusChanged, map[string]any{"state": tmt.StateBlocked, "message": "need keys"})
	cases := []struct {
		rule Rule
		want bool
	}{
		{Rule{On: []string{"status.changed"}}, true},
		{Rule{On: []string{"status.*"}}, true},
		{Rule{On: []string{"task.removed"}}, false},
		{Rule{On: []string{"status.changed"}, When: map[string][]string{"state": {"finished", "blocked"}}}, true},
		{Rule{On: []string{"status.changed"}, When: map[string][]string{"state": {"finished"}}}, false},
		{Rule{On: []string{"*"}, When: map[string][]string{"parent": {"work-root"}}}, true},
		{Rule{On: []string{"*"}, When: map[string][]string{"repo": {"api"}}}, false},
	}
	for i, c := range cases {
		if got := c.rule.Matches(blocked); got != c.want {
			t.Errorf("case %d: Matches = %v; want %v", i, got, c.want)
		}
	}
	if got := Describe(blocked); got != "status.changed: blocked need keys" {
		t.Errorf("Describe = %q", got)
	}
}

func waitFor(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(data), "END\n") {
			return string(data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s was never written", path)
	return ""
}

func TestFireRunsDetachedCommandWithEvent(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	taskDir := filepath.Join(dir, "task")
	if err := os.Mkdir(taskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	var notified []string
	r := &Runner{
		Dir: filepath.Join(dir, ".tmt"),
		Rules: []Rule{{
			On:     []string{"status.changed"},
			Run:    `{ cat; echo "$TMT_TOPIC $TMT_STATE $TMT_MESSAGE $TMT_IN_HOOK $PWD"; echo END; } > ` + out,
			Notify: true,
		}},
		Notify: func(_ context.Context, title, body string) error {
			notified = append(notified, title+"|"+body)
			return nil
		},
		Getenv: func(string) string { return "" },
	}
	r.Fire(context.Background(), tmt.Task{Dir: taskDir}, event(tmt.EventStatusChanged, map[string]any{"state": "finished", "message": "all done"}))
	got := waitFor(t, out)
	if !strings.Contains(got, `"type":"status.changed"`) {
		t.Fatalf("stdin did not carry the event: %q", got)
	}
	if !strings.Contains(got, "work-login finished all done 1 "+taskDir) {
		t.Fatalf("env = %q", got)
	}
	if len(notified) != 1 || notified[0] != "tmt work-login|status.changed: finished all done" {
		t.Fatalf("notified = %v", notified)
	}
	if log, err := os.ReadFile(filepath.Join(r.Dir, logName)); err != nil || !strings.Contains(string(log), "#7 status.changed work-login") {
		t.Fatalf("hooks.log = %q, %v", log, err)
	}
}

func TestFireSkipsInsideHooks(t *testing.T) {
	r := &Runner{
		Rules:  []Rule{{On: []string{"*"}, Notify: true}},
		Notify: func(context.Context, string, string) error { t.Fatal("notified from inside a hook"); return nil },
		Getenv: func(k string) string {
			if k == EnvInHook {
				return "1"
			}
			return ""
		},
	}
	r.Fire(context.Background(), tmt.Task{}, event(tmt.EventTaskRemoved, nil))
}
