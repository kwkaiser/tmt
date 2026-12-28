package cli

import (
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func TestNewApp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	a, cleanup, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	if cleanup != nil {
		defer cleanup()
	}
	app := a.(*tmt.App)
	if app.Config.Root != dir+"/tasks" {
		t.Fatalf("Root = %q", app.Config.Root)
	}
}
