package agenthooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
)

type Hook struct {
	Event   string
	Matcher string
}

func Marker(agent string) string {
	return " __hook " + agent + " "
}

func owned(cmd, agent string) bool {
	return strings.Contains(cmd, Marker(agent)) || strings.Contains(cmd, " _hook "+agent+" ")
}

func Command(self, agent, event string) string {
	return shellQuote(self) + Marker(agent) + event
}

func Write(path, self, agent string, hooks []Hook) error {
	cfg := map[string]any{}
	mode := fs.FileMode(0o644)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if len(bytes.TrimSpace(data)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.UseNumber()
			if err := dec.Decode(&cfg); err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			if cfg == nil {
				cfg = map[string]any{}
			}
		}
	}
	events, ok := cfg["hooks"].(map[string]any)
	if !ok {
		if cfg["hooks"] != nil {
			return fmt.Errorf("parse %s: hooks is not an object", path)
		}
		events = map[string]any{}
	}
	for name, groups := range events {
		kept := withoutOwned(groups, agent)
		if len(kept) == 0 {
			delete(events, name)
		} else {
			events[name] = kept
		}
	}
	for _, h := range hooks {
		group := map[string]any{
			"hooks": []any{map[string]any{
				"type":    "command",
				"command": Command(self, agent, h.Event),
				"timeout": 10,
			}},
		}
		if h.Matcher != "" {
			group["matcher"] = h.Matcher
		}
		existing, _ := events[h.Event].([]any)
		events[h.Event] = append(existing, group)
	}
	cfg["hooks"] = events
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	if bytes.Equal(buf.Bytes(), data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return taskfiles.WriteAtomic(path, buf.Bytes(), mode)
}

func withoutOwned(groups any, agent string) []any {
	list, ok := groups.([]any)
	if !ok {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(list), func(g any) bool {
		m, ok := g.(map[string]any)
		if !ok {
			return false
		}
		hs, _ := m["hooks"].([]any)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if cmd, _ := hm["command"].(string); owned(cmd, agent) {
				return true
			}
		}
		return false
	})
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
