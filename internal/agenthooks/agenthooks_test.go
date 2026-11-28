package agenthooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteMergesWithExistingSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{"permissions":{"allow":["Bash(ls)"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]},{"hooks":[{"type":"command","command":"'/old/tmt' _hook claude Stop"}]}]}}`
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks := []Hook{{Event: "Stop"}, {Event: "SessionStart", Matcher: "startup"}}
	for range 2 {
		if err := Write(path, "/new/tmt", "claude", hooks); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Permissions map[string]any `json:"permissions"`
		Hooks       map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Permissions == nil {
		t.Fatal("permissions were dropped")
	}
	stop := cfg.Hooks["Stop"]
	if len(stop) != 2 || stop[0].Hooks[0].Command != "say done" || stop[1].Hooks[0].Command != "'/new/tmt' __hook claude Stop" {
		t.Fatalf("Stop = %+v", stop)
	}
	start := cfg.Hooks["SessionStart"]
	if len(start) != 1 || start[0].Matcher != "startup" || !strings.HasSuffix(start[0].Hooks[0].Command, "__hook claude SessionStart") {
		t.Fatalf("SessionStart = %+v", start)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}
}

func TestWriteLeavesOtherAgentsAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := Write(path, "/tmt", "codex", []Hook{{Event: "Stop"}}); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, "/tmt", "claude", []Hook{{Event: "Stop"}}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "__hook codex Stop") || !strings.Contains(string(data), "__hook claude Stop") {
		t.Fatalf("hooks = %s", data)
	}
}
