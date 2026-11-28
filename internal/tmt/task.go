package tmt

import (
	"context"
	"errors"
	"time"
)

var ErrTaskNotFound = errors.New("task not found")

const PromptFile = ".tmt-prompt"

type Task struct {
	Dir     string
	Topic   string
	Base    string
	Branch  string
	Session string
	Parent  string
	Prompt  string
}

type EntryKind int

const (
	EntryWorktree EntryKind = iota
	EntryLink
)

type Entry struct {
	Name string
	Kind EntryKind
}

type AgentState string

const (
	StateCreating AgentState = "creating"
	StateRunning  AgentState = "running"
	StateBlocked  AgentState = "blocked"
	StateFinished AgentState = "finished"
)

type Activity string

const (
	ActivityWorking Activity = "working"
	ActivityIdle    Activity = "idle"
	ActivityWaiting Activity = "waiting"
	ActivityExited  Activity = "exited"
)

const (
	EnvTask = "TMT_TASK"
	EnvDir  = "TMT_DIR"
)

type TaskStatus struct {
	State          AgentState
	Message        string
	Updated        time.Time
	Auto           bool
	Activity       Activity
	ActivityReason string
	ActivityAt     time.Time
}

type Message struct {
	ID   string    `json:"id"`
	From string    `json:"from,omitempty"`
	Sent time.Time `json:"sent"`
	Text string    `json:"text"`
}

type TaskStore interface {
	List(ctx context.Context) ([]Task, error)
	ByTopic(ctx context.Context, topic string) (Task, error)
	BySession(ctx context.Context, session string) (Task, error)
	Containing(ctx context.Context, path string) (Task, error)
	Create(ctx context.Context, t Task) error
	Remove(ctx context.Context, t Task) error

	Entries(ctx context.Context, t Task) ([]Entry, error)
	Link(ctx context.Context, t Task, repo string) error
	Unlink(ctx context.Context, t Task, repo string) error
	LinkMissing(ctx context.Context, t Task) ([]string, error)

	Send(ctx context.Context, t Task, m Message) (Message, error)
	Inbox(ctx context.Context, t Task) ([]Message, error)
	ClaimInbox(ctx context.Context, t Task) ([]Message, error)

	SetPrompt(ctx context.Context, t Task, prompt string) error
	SetStatus(ctx context.Context, t Task, s TaskStatus) error
	Status(ctx context.Context, t Task) (TaskStatus, bool, error)
}
