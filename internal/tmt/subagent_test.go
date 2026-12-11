package tmt_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func hookJSON(t *testing.T, fields map[string]string) *strings.Reader {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReader(string(data))
}

func spawnAgent(t *testing.T, e *env, id, cwd string) string {
	t.Helper()
	var out bytes.Buffer
	if err := e.app.AgentWorktree(context.Background(), hookJSON(t, map[string]string{"name": "agent-" + id, "cwd": cwd}), &out); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}

func TestAgentWorktreeFromTask(t *testing.T) {
	e, _, wt := localRepoEnv(t)
	ensured := len(e.mux.ensured)
	dir := spawnAgent(t, e, "abc123", wt)

	task := e.task(t, "work-agent-abc123")
	if dir != task.Dir {
		t.Fatalf("printed %q; want %q", dir, task.Dir)
	}
	if task.Branch != "u/me/agent-abc123-1" {
		t.Fatalf("branch = %q", task.Branch)
	}
	if _, err := os.Stat(filepath.Join(dir, "api", ".git")); err != nil {
		t.Fatalf("api worktree missing: %v", err)
	}
	if st := e.status(t, task); st.State != tmt.StateRunning {
		t.Fatalf("status = %+v", st)
	}
	if len(e.mux.ensured) != ensured {
		t.Fatalf("headless task opened a session: %+v", e.mux.ensured[ensured:])
	}
}

func TestAgentWorktreeFromRepo(t *testing.T) {
	e, _, _ := localRepoEnv(t)
	dir := spawnAgent(t, e, "r1", filepath.Join(e.base, "api"))
	if _, err := os.Stat(filepath.Join(dir, "api", ".git")); err != nil {
		t.Fatalf("api worktree missing: %v", err)
	}
}

func TestAgentWorktreeOutsideRepoFails(t *testing.T) {
	e, _, _ := localRepoEnv(t)
	err := e.app.AgentWorktree(context.Background(), hookJSON(t, map[string]string{"name": "agent-x", "cwd": e.root}), &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected an error outside any task or repo")
	}
}

func TestAgentStartOpensViewerAndInjectsContext(t *testing.T) {
	e, _, wt := localRepoEnv(t)
	dir := spawnAgent(t, e, "abc123", wt)
	e.mux.pane = "w1"

	var out bytes.Buffer
	in := hookJSON(t, map[string]string{
		"agent_id":        "abc123",
		"agent_type":      "general-purpose",
		"cwd":             dir,
		"session_id":      "s1",
		"transcript_path": "/p/s1.jsonl",
	})
	if err := e.app.AgentStart(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.created) != 1 || e.mux.created[0].Name != "agent-abc123" || e.mux.created[0].Dir != dir {
		t.Fatalf("created = %+v", e.mux.created)
	}
	if got, want := e.mux.ran["%new"], "/bin/tmt __follow /p/s1/subagents/agent-abc123.jsonl"; got != want {
		t.Fatalf("ran %q; want %q", got, want)
	}
	if len(e.mux.focused) != 0 {
		t.Fatalf("focused = %v; the viewer must not steal focus", e.mux.focused)
	}
	var got struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %q", err, out.String())
	}
	if got.HookSpecificOutput.HookEventName != "SubagentStart" || !strings.Contains(got.HookSpecificOutput.AdditionalContext, dir) {
		t.Fatalf("output = %+v", got)
	}
}

func TestAgentStartSkipsExploreAndForeignCwd(t *testing.T) {
	e, _, wt := localRepoEnv(t)
	e.mux.pane = "w1"
	var out bytes.Buffer
	in := hookJSON(t, map[string]string{"agent_id": "e1", "agent_type": "Explore", "cwd": wt, "session_id": "s1", "transcript_path": "/p/s1.jsonl"})
	if err := e.app.AgentStart(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.created) != 0 || out.Len() != 0 {
		t.Fatalf("Explore: created = %+v, out = %q", e.mux.created, out.String())
	}

	in = hookJSON(t, map[string]string{"agent_id": "g1", "agent_type": "general-purpose", "cwd": wt, "session_id": "s1", "transcript_path": "/p/s1.jsonl"})
	if err := e.app.AgentStart(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.created) != 1 || out.Len() != 0 {
		t.Fatalf("unisolated agent: created = %+v, out = %q", e.mux.created, out.String())
	}
}

func TestAgentStopRemovesCleanTaskAndKeepsWork(t *testing.T) {
	e, parent, wt := localRepoEnv(t)
	e.mux.pane = "w1"
	e.mux.windows = map[string]tmt.WindowID{"w1/agent-clean": "@7"}
	clean := spawnAgent(t, e, "clean", wt)
	busy := spawnAgent(t, e, "busy", wt)
	commitFile(t, filepath.Join(busy, "api"), "d")

	ctx := context.Background()
	if err := e.app.AgentStop(ctx, hookJSON(t, map[string]string{"agent_id": "clean", "cwd": clean})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(clean); !os.IsNotExist(err) {
		t.Fatalf("clean agent task left behind: %v", err)
	}
	if len(e.mux.killedWindows) != 1 || e.mux.killedWindows[0] != "@7" {
		t.Fatalf("killed windows = %v", e.mux.killedWindows)
	}

	if err := e.app.AgentStop(ctx, hookJSON(t, map[string]string{"agent_id": "busy", "cwd": busy})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(busy); err != nil {
		t.Fatalf("agent task with commits was removed: %v", err)
	}

	if err := e.app.AgentStop(ctx, hookJSON(t, map[string]string{"agent_id": "other", "cwd": wt})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(parent.Dir); err != nil {
		t.Fatalf("parent task was removed: %v", err)
	}
}

func TestFollowRendersTranscript(t *testing.T) {
	e := newEnv(t)
	path := filepath.Join(t.TempDir(), "agent.jsonl")
	lines := []string{
		`{"type":"user","message":{"content":"run pwd"}}`,
		`{"type":"attachment","attachment":{}}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":""},{"type":"tool_use","name":"Bash","input":{"command":"pwd","description":"print dir"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"/t/a\nmore","is_error":false}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if err := e.app.Follow(ctx, path); err != nil {
		t.Fatal(err)
	}
	want := "prompt\nrun pwd\n\n▸ Bash pwd\n  ↳ /t/a (+1 lines)\ndone\n\n"
	if got := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(e.out.String(), ""); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
