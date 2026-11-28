package flock

import (
	"os"
	"path/filepath"
)

type Lock struct {
	f *os.File
}

func open(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
}

func Acquire(path string) (*Lock, error) {
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	if _, err := lock(f, true); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

func TryAcquire(path string) (*Lock, bool, error) {
	f, err := open(path)
	if err != nil {
		return nil, false, err
	}
	ok, err := lock(f, false)
	if err != nil || !ok {
		f.Close()
		return nil, false, err
	}
	return &Lock{f: f}, true, nil
}

func (l *Lock) Release() {
	_ = l.f.Close()
}
