package tmt

import (
	"context"
	"time"
)

type EventType string

const (
	EventTaskCreated      EventType = "task.created"
	EventTaskReady        EventType = "task.ready"
	EventTaskFailed       EventType = "task.failed"
	EventTaskRemoved      EventType = "task.removed"
	EventRepoAdded        EventType = "repo.added"
	EventStatusChanged    EventType = "status.changed"
	EventSessionOpened    EventType = "session.opened"
	EventSessionClosed    EventType = "session.closed"
	EventCommitsPushed    EventType = "commits.pushed"
	EventPRChanged        EventType = "pr.changed"
	EventAgentActivity    EventType = "agent.activity"
	EventMessageSent      EventType = "message.sent"
	EventMessageDelivered EventType = "message.delivered"
	EventLogGap           EventType = "log.gap"
)

const EventVersion = 1

const (
	SourceCLI        = "cli"
	SourceReconciler = "reconciler"
)

type Event struct {
	V      int            `json:"v"`
	Seq    uint64         `json:"seq"`
	TS     time.Time      `json:"ts"`
	Type   EventType      `json:"type"`
	Topic  string         `json:"topic,omitempty"`
	Parent string         `json:"parent,omitempty"`
	Source string         `json:"source"`
	Data   map[string]any `json:"data,omitempty"`
}

type EventLog interface {
	Append(ctx context.Context, e Event) (Event, error)
	Last(ctx context.Context) (uint64, error)
	Read(ctx context.Context, since uint64, fn func(Event) error) (uint64, error)
	Follow(ctx context.Context, since uint64, fn func(Event) error) error
	Prune(ctx context.Context) error
}

type EventHooks interface {
	Fire(ctx context.Context, t Task, e Event)
}

func (a *App) emit(ctx context.Context, t Task, typ EventType, source string, data map[string]any) {
	if a.Events == nil {
		return
	}
	e, err := a.Events.Append(ctx, Event{
		V:      EventVersion,
		TS:     a.now().UTC(),
		Type:   typ,
		Topic:  t.Topic,
		Parent: t.Parent,
		Source: source,
		Data:   data,
	})
	if err != nil {
		a.warnf("could not record %s event: %v", typ, err)
		return
	}
	if a.Hooks != nil {
		a.Hooks.Fire(ctx, t, e)
	}
}
