package cli

import (
	"path/filepath"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func TestNewAppMux(t *testing.T) {
	cases := []struct {
		name    string
		mux     string
		noMux   bool
		wantMux bool
	}{
		{"default", "", false, true},
		{"disabled", "none", true, false},
		{"tmux", "tmux", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("TMT_CONFIG", filepath.Join(dir, "config.yaml"))
			t.Setenv("TMT_MUX", c.mux)
			a, cleanup, err := newApp()
			if err != nil {
				t.Fatal(err)
			}
			if cleanup != nil {
				defer cleanup()
			}
			app := a.(*tmt.App)
			if app.Config.NoMux != c.noMux {
				t.Fatalf("NoMux = %v; want %v", app.Config.NoMux, c.noMux)
			}
			if (app.Mux != nil) != c.wantMux {
				t.Fatalf("Mux = %T; want non-nil = %v", app.Mux, c.wantMux)
			}
		})
	}
}
