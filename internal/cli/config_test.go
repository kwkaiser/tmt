package cli

import (
	"errors"
	"reflect"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func executable() (string, error) { return "/bin/tmt", nil }

func TestConfigDefaults(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"HOME": "/home/k"}), executable)
	if err != nil {
		t.Fatal(err)
	}
	want := tmt.Config{
		Root:         "/home/k/tasks",
		BranchPrefix: "u/kwkaiser/",
		CloneNames:   []string{"node_modules", ".env", ".env.local", ".env.mcp"},
		Self:         "/bin/tmt",
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config = %#v; want %#v", cfg, want)
	}
}

func TestConfigEnv(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"HOME":              "/home/k",
		"TMT_ROOT":          "/srv/tasks",
		"TMT_BRANCH_PREFIX": "kk/",
		"TMT_CLONE":         "  a\tb\n c ",
	}), executable)
	if err != nil {
		t.Fatal(err)
	}
	want := tmt.Config{
		Root:         "/srv/tasks",
		BranchPrefix: "kk/",
		CloneNames:   []string{"a", "b", "c"},
		Self:         "/bin/tmt",
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config = %#v; want %#v", cfg, want)
	}
}

func TestConfigExecutableError(t *testing.T) {
	_, err := loadConfig(env(nil), func() (string, error) { return "", errors.New("no exe") })
	if err == nil || err.Error() != "no exe" {
		t.Fatalf("err = %v", err)
	}
}
