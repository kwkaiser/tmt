package userhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const (
	EnvInHook   = "TMT_IN_HOOK"
	logName     = "hooks.log"
	maxLogBytes = 1 << 20
)

type Rule struct {
	On     []string
	When   map[string][]string
	Run    string
	Notify bool
}

type Runner struct {
	Rules  []Rule
	Dir    string
	Notify func(ctx context.Context, title, body string) error
	Getenv func(string) string
	Warn   func(format string, args ...any)
}

var _ tmt.EventHooks = (*Runner)(nil)

func (r *Runner) getenv(key string) string {
	if r.Getenv != nil {
		return r.Getenv(key)
	}
	return os.Getenv(key)
}

func (r *Runner) warnf(format string, args ...any) {
	if r.Warn != nil {
		r.Warn(format, args...)
	}
}

func (r *Runner) Fire(ctx context.Context, t tmt.Task, e tmt.Event) {
	if r.getenv(EnvInHook) != "" {
		return
	}
	for _, rule := range r.Rules {
		if !rule.Matches(e) {
			continue
		}
		if rule.Notify && r.Notify != nil {
			if err := r.Notify(ctx, Title(e), Describe(e)); err != nil {
				r.warnf("hook notify: %v", err)
			}
		}
		if rule.Run != "" {
			if err := r.start(t, e, rule.Run); err != nil {
				r.warnf("hook %q: %v", rule.Run, err)
			}
		}
	}
}

func (rule Rule) Matches(e tmt.Event) bool {
	if !slices.ContainsFunc(rule.On, func(on string) bool { return matchType(on, e.Type) }) {
		return false
	}
	for key, want := range rule.When {
		if !slices.Contains(want, field(e, key)) {
			return false
		}
	}
	return true
}

func matchType(pattern string, typ tmt.EventType) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(string(typ), prefix)
	}
	return pattern == string(typ)
}

func field(e tmt.Event, key string) string {
	switch key {
	case "type":
		return string(e.Type)
	case "topic":
		return e.Topic
	case "parent":
		return e.Parent
	case "source":
		return e.Source
	}
	v, ok := e.Data[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if s, ok := v.(fmt.Stringer); ok {
		return s.String()
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return strings.Trim(string(data), `"`)
}

func Title(e tmt.Event) string {
	if e.Topic == "" {
		return "tmt"
	}
	return "tmt " + e.Topic
}

func Describe(e tmt.Event) string {
	var parts []string
	for _, k := range []string{"state", "activity", "repo", "message", "reason", "error"} {
		if v := field(e, k); v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return string(e.Type)
	}
	return string(e.Type) + ": " + strings.Join(parts, " ")
}

func (r *Runner) env(t tmt.Task, e tmt.Event, payload []byte) []string {
	env := append(os.Environ(),
		EnvInHook+"=1",
		"TMT_EVENT="+string(payload),
		"TMT_EVENT_TYPE="+string(e.Type),
		"TMT_TOPIC="+e.Topic,
		"TMT_PARENT="+e.Parent,
		"TMT_STATE="+field(e, "state"),
		"TMT_ACTIVITY="+field(e, "activity"),
		"TMT_MESSAGE="+field(e, "message"),
		"TMT_SEQ="+fmt.Sprint(e.Seq),
	)
	if t.Dir != "" {
		env = append(env, tmt.EnvDir+"="+t.Dir)
	}
	return env
}

func (r *Runner) start(t tmt.Task, e tmt.Event, command string) error {
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return err
	}
	in, err := os.CreateTemp(r.Dir, "hook-event-*.json")
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.Remove(in.Name())
	if _, err := in.Write(append(payload, '\n')); err != nil {
		return err
	}
	if _, err := in.Seek(0, 0); err != nil {
		return err
	}
	logf, err := r.openLog()
	if err != nil {
		return err
	}
	defer logf.Close()
	fmt.Fprintf(logf, "--- #%d %s %s: %s\n", e.Seq, e.Type, e.Topic, command)
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Stdin = in
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.Env = r.env(t, e, payload)
	if t.Dir != "" {
		if fi, err := os.Stat(t.Dir); err == nil && fi.IsDir() {
			cmd.Dir = t.Dir
		}
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (r *Runner) openLog() (*os.File, error) {
	path := filepath.Join(r.Dir, logName)
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLogBytes {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
}
