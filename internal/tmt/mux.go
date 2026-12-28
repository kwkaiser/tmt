package tmt

import (
	"context"
	"errors"
)

var (
	ErrForeignSession = errors.New("session exists but does not belong to this task")
	ErrMuxDisabled    = errors.New("multiplexer integration is disabled")
)

type WindowID string

type PaneID string

type Pane struct {
	ID   PaneID
	Idle bool
}

type Window struct {
	Name string
	Dir  string
}

type MuxStatus int

const (
	MuxReady MuxStatus = iota
	MuxWorking
	MuxBlocked
)

type Session struct {
	Name     string
	Dir      string
	Owner    string
	RootName string
	Command  string
	Windows  []Window
}

type Mux interface {
	CurrentSession(ctx context.Context) (string, error)
	PaneSession(ctx context.Context) (string, error)
	HasSession(ctx context.Context, name string) (bool, error)
	Sessions(ctx context.Context) ([]string, error)
	EnsureSession(ctx context.Context, s Session) error
	Attach(ctx context.Context, name string) error
	KillSession(ctx context.Context, name string) error
	SetStatus(ctx context.Context, s MuxStatus, msg string) error

	FindWindow(ctx context.Context, session, name string) (WindowID, bool, error)
	NewWindow(ctx context.Context, session string, w Window) (WindowID, error)
	SelectWindow(ctx context.Context, id WindowID) error
	KillWindow(ctx context.Context, id WindowID) error

	Panes(ctx context.Context, id WindowID) ([]Pane, error)
	SplitWindow(ctx context.Context, id WindowID, dir string) (PaneID, error)
	RunInPane(ctx context.Context, id PaneID, command string) error
	SelectPane(ctx context.Context, id PaneID) error
}
