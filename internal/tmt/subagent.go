package tmt

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const agentTopicPrefix = "agent-"

var unwatchedAgents = []string{"Explore", "Plan"}

type agentHookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	Name           string `json:"name"`
	AgentID        string `json:"agent_id"`
	AgentType      string `json:"agent_type"`
}

func readAgentHook(in io.Reader) (agentHookInput, error) {
	var h agentHookInput
	if err := json.NewDecoder(in).Decode(&h); err != nil {
		return h, fmt.Errorf("read hook input: %w", err)
	}
	return h, nil
}

func (a *App) AgentWorktree(ctx context.Context, in io.Reader, out io.Writer) error {
	a.Out = a.Err
	h, err := readAgentHook(in)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(h.Name, agentTopicPrefix) {
		h.Name = agentTopicPrefix + h.Name
	}
	base, repos, err := a.agentRepos(ctx, h.Cwd)
	if err != nil {
		return err
	}
	t, err := a.create(ctx, NewOptions{Base: base, Topic: h.Name, Repos: repos, Headless: true})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, t.Dir)
	return err
}

func (a *App) agentRepos(ctx context.Context, cwd string) (string, []string, error) {
	t, err := a.Tasks.Containing(ctx, cwd)
	switch {
	case err == nil:
		wts, err := a.worktrees(ctx, t)
		if err != nil {
			return "", nil, err
		}
		if rel, err := filepath.Rel(t.Dir, cwd); err == nil {
			if repo := strings.Split(rel, string(filepath.Separator))[0]; repo != "." && !slices.Contains(wts, repo) {
				wts = append(wts, repo)
			}
		}
		if len(wts) > 0 {
			return t.Base, wts, a.checkRepos(t.Base, wts)
		}
	case !errors.Is(err, ErrTaskNotFound):
		return "", nil, err
	}
	repo, ok, err := a.Git.Find(ctx, cwd)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, fmt.Errorf("%s is not inside a task or git repo", cwd)
	}
	return filepath.Dir(repo.Path()), []string{filepath.Base(repo.Path())}, nil
}

func (a *App) agentTask(ctx context.Context, h agentHookInput) (Task, bool) {
	t, err := a.Tasks.Containing(ctx, h.Cwd)
	if err != nil || h.AgentID == "" || !strings.HasSuffix(t.Topic, "-"+agentTopicPrefix+h.AgentID) {
		return Task{}, false
	}
	return t, true
}

func agentWindow(h agentHookInput) string {
	id := h.AgentID
	if len(id) > 8 {
		id = id[:8]
	}
	return agentTopicPrefix + id
}

func agentTranscript(h agentHookInput) string {
	if h.TranscriptPath == "" || h.SessionID == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(h.TranscriptPath), h.SessionID, "subagents", agentTopicPrefix+h.AgentID+".jsonl")
}

func (a *App) AgentStart(ctx context.Context, in io.Reader, out io.Writer) error {
	a.Out = a.Err
	h, err := readAgentHook(in)
	if err != nil {
		return err
	}
	if slices.Contains(unwatchedAgents, h.AgentType) {
		return nil
	}
	if err := a.openAgentWindow(ctx, h); err != nil {
		a.warnf("could not open a window for agent %s: %v", h.AgentID, err)
	}
	t, ok := a.agentTask(ctx, h)
	if !ok {
		return nil
	}
	text, err := a.agentContext(ctx, t)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]string{
			"hookEventName":     "SubagentStart",
			"additionalContext": text,
		},
	})
}

func (a *App) agentContext(ctx context.Context, t Task) (string, error) {
	text, err := a.Agent.ReadContext(ctx, t)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Your working directory %s is a tmt task.\n\n%s", t.Dir, text)
	if fi, err := os.Stat(filepath.Join(t.Dir, ".envrc")); err == nil && fi.Mode().IsRegular() {
		fmt.Fprintf(&b, "\nCommands that need the task's dev shell (compilers, linters, test runners) must run through `direnv exec %s <command>`.\n", shellWord(t.Dir))
	}
	return b.String(), nil
}

func (a *App) openAgentWindow(ctx context.Context, h agentHookInput) error {
	if !a.muxEnabled() {
		return nil
	}
	path := agentTranscript(h)
	if path == "" {
		return nil
	}
	session, err := a.Mux.PaneSession(ctx)
	if err != nil || session == "" {
		return err
	}
	name := agentWindow(h)
	if _, found, err := a.Mux.FindWindow(ctx, session, name); err != nil || found {
		return err
	}
	id, err := a.Mux.NewWindow(ctx, session, Window{Name: name, Dir: h.Cwd})
	if err != nil {
		return err
	}
	panes, err := a.Mux.Panes(ctx, id)
	if err != nil {
		return err
	}
	if len(panes) == 0 {
		return fmt.Errorf("window %s has no panes", id)
	}
	return a.Mux.RunInPane(ctx, panes[0].ID, shellCommand([]string{a.Config.Self, "__follow", path}))
}

func (a *App) AgentStop(ctx context.Context, in io.Reader) error {
	a.Out = a.Err
	h, err := readAgentHook(in)
	if err != nil {
		return err
	}
	if a.muxEnabled() {
		if session, err := a.Mux.PaneSession(ctx); err == nil && session != "" {
			if id, found, err := a.Mux.FindWindow(ctx, session, agentWindow(h)); err == nil && found {
				if err := a.Mux.KillWindow(ctx, id); err != nil {
					a.warnf("%v", err)
				}
			}
		}
	}
	t, ok := a.agentTask(ctx, h)
	if !ok {
		return nil
	}
	err = a.removeTask(ctx, t, removeOptions{})
	if errors.Is(err, ErrUnsafe) {
		a.logf("kept %s at %s", t.Topic, t.Dir)
		return nil
	}
	return err
}

func (a *App) Follow(ctx context.Context, path string) error {
	f, err := waitOpen(ctx, path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var partial []byte
	for {
		line, err := r.ReadBytes('\n')
		partial = append(partial, line...)
		if errors.Is(err, io.EOF) {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		if err != nil {
			return err
		}
		a.renderTranscriptLine(partial)
		partial = nil
	}
}

func waitOpen(ctx context.Context, path string) (*os.File, error) {
	for {
		f, err := os.Open(path)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

type transcriptEntry struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type transcriptBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}

func (a *App) renderTranscriptLine(line []byte) {
	var e transcriptEntry
	if json.Unmarshal(line, &e) != nil || (e.Type != "assistant" && e.Type != "user") {
		return
	}
	th := a.Config.Theme
	var text string
	if json.Unmarshal(e.Message.Content, &text) == nil {
		fmt.Fprintf(a.Out, "%s\n%s\n\n", paint(th.Accent, "prompt"), strings.TrimSpace(text))
		return
	}
	var blocks []transcriptBlock
	if json.Unmarshal(e.Message.Content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if e.Type == "assistant" && strings.TrimSpace(b.Text) != "" {
				fmt.Fprintf(a.Out, "%s\n\n", strings.TrimSpace(b.Text))
			}
		case "tool_use":
			fmt.Fprintf(a.Out, "%s %s\n", paint(th.Accent, "▸ "+b.Name), toolSummary(b.Input))
		case "tool_result":
			fmt.Fprintf(a.Out, "  %s\n", paint(th.Dim, resultSummary(b)))
		}
	}
}

func toolSummary(input json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "pattern", "url", "query", "description", "prompt"} {
		if v, ok := fields[k].(string); ok && v != "" {
			return truncate(firstLine(v), 160)
		}
	}
	return truncate(string(input), 160)
}

func resultSummary(b transcriptBlock) string {
	var text string
	if json.Unmarshal(b.Content, &text) != nil {
		var parts []transcriptBlock
		if json.Unmarshal(b.Content, &parts) == nil {
			for _, p := range parts {
				text += p.Text
			}
		}
	}
	text = strings.TrimSpace(text)
	lines := 0
	if text != "" {
		lines = strings.Count(text, "\n") + 1
	}
	if b.IsError {
		return "↳ error: " + truncate(firstLine(text), 160)
	}
	if lines <= 1 {
		return "↳ " + truncate(text, 160)
	}
	return fmt.Sprintf("↳ %s (+%d lines)", truncate(firstLine(text), 120), lines-1)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
