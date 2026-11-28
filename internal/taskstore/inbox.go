package taskstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const (
	inboxDir = ".tmt-inbox"
	readDir  = "read"
	keepRead = 100
)

func inbox(t tmt.Task) string {
	return filepath.Join(t.Dir, inboxDir)
}

func (s *Store) Send(ctx context.Context, t tmt.Task, m tmt.Message) (tmt.Message, error) {
	if err := os.MkdirAll(inbox(t), 0o755); err != nil {
		return m, err
	}
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return m, err
	}
	m.ID = fmt.Sprintf("%020d-%s", time.Now().UnixNano(), hex.EncodeToString(suffix))
	data, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	return m, taskfiles.WriteAtomic(filepath.Join(inbox(t), m.ID+".json"), append(data, '\n'), 0o644)
}

func pending(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func readMessage(path string) (tmt.Message, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tmt.Message{}, err
	}
	var m tmt.Message
	if err := json.Unmarshal(data, &m); err != nil {
		return tmt.Message{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return m, nil
}

func (s *Store) Inbox(ctx context.Context, t tmt.Task) ([]tmt.Message, error) {
	names, err := pending(inbox(t))
	if err != nil {
		return nil, err
	}
	var msgs []tmt.Message
	for _, n := range names {
		m, err := readMessage(filepath.Join(inbox(t), n))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	return msgs, nil
}

func (s *Store) ClaimInbox(ctx context.Context, t tmt.Task) ([]tmt.Message, error) {
	names, err := pending(inbox(t))
	if err != nil || len(names) == 0 {
		return nil, err
	}
	read := filepath.Join(inbox(t), readDir)
	if err := os.MkdirAll(read, 0o755); err != nil {
		return nil, err
	}
	var msgs []tmt.Message
	for _, n := range names {
		claimed := filepath.Join(read, n)
		if err := os.Rename(filepath.Join(inbox(t), n), claimed); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return msgs, err
		}
		m, err := readMessage(claimed)
		if err != nil {
			return msgs, err
		}
		msgs = append(msgs, m)
	}
	trimRead(read)
	return msgs, nil
}

func trimRead(dir string) {
	names, err := pending(dir)
	if err != nil || len(names) <= keepRead {
		return
	}
	for _, n := range names[:len(names)-keepRead] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}
