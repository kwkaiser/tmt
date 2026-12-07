package tmt_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

type keyPicker struct {
	key  string
	item string
}

func (p keyPicker) Pick(_ context.Context, pk tmt.Pick) (tmt.Picked, bool, error) {
	for _, it := range pk.Items {
		if it.Key == p.item {
			return tmt.Picked{Key: p.key, Items: []tmt.PickItem{it}}, true, nil
		}
	}
	return tmt.Picked{}, false, nil
}

func TestPickMakeWorktreeRunsInBackground(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(e.base, "api", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	e.mux.live[task.Session] = true
	e.environ["TMT_ROOT"] = e.root
	t.Chdir(task.Dir)
	e.app.Picker = keyPicker{key: "ctrl-w", item: "api"}

	if err := e.app.Pick(ctx); err != nil {
		t.Fatal(err)
	}
	if want := []tmt.Window{{Name: "api", Dir: task.Dir}}; !reflect.DeepEqual(e.mux.created, want) {
		t.Fatalf("created = %v; want %v", e.mux.created, want)
	}
	want := "export TMT_ROOT='" + e.root + "' && /bin/tmt add -t work-login api && cd " + filepath.Join(task.Dir, "api")
	if got := e.mux.ran["%new"]; got != want {
		t.Fatalf("ran = %q; want %q", got, want)
	}
	if len(e.mux.focused) != 0 {
		t.Fatalf("focused = %v; want none", e.mux.focused)
	}
	if fi, err := os.Lstat(filepath.Join(task.Dir, "api")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("api should still be a link until the background add runs: %v, %v", fi, err)
	}
}
