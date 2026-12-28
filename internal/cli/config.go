package cli

import (
	"path/filepath"
	"strings"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func envOr(getenv func(string) string, name, fallback string) string {
	if v := getenv(name); v != "" {
		return v
	}
	return fallback
}

func loadConfig(getenv func(string) string, executable func() (string, error)) (tmt.Config, error) {
	self, err := executable()
	if err != nil {
		return tmt.Config{}, err
	}
	return tmt.Config{
		Root:         envOr(getenv, "TMT_ROOT", filepath.Join(getenv("HOME"), "tasks")),
		BranchPrefix: envOr(getenv, "TMT_BRANCH_PREFIX", "u/kwkaiser/"),
		CloneNames:   strings.Fields(envOr(getenv, "TMT_CLONE", "node_modules .env .env.local .env.mcp")),
		Self:         self,
	}, nil
}
