package tmt

import (
	"context"
	"fmt"
	"time"
)

type StatusOptions struct {
	Topic   string
	State   AgentState
	Message string
}

var muxStates = map[AgentState]MuxStatus{
	StateRunning:  MuxReady,
	StateBlocked:  MuxBlocked,
	StateFinished: MuxReady,
}

func (a *App) recordStatus(ctx context.Context, t Task, s AgentState, msg string) {
	if err := a.writeStatus(ctx, t, s, msg, SourceCLI); err != nil {
		a.warnf("%v", err)
	}
}

func (a *App) writeStatus(ctx context.Context, t Task, s AgentState, msg, source string) error {
	prev, _, err := a.Tasks.Status(ctx, t)
	if err != nil {
		return err
	}
	next := prev
	next.State, next.Message, next.Updated = s, msg, a.now()
	next.Auto = false
	if err := a.Tasks.SetStatus(ctx, t, next); err != nil {
		return err
	}
	data := map[string]any{"state": s, "prev": prev.State}
	if msg != "" {
		data["message"] = msg
	}
	a.emit(ctx, t, EventStatusChanged, source, data)
	return nil
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) SetAgentStatus(ctx context.Context, o StatusOptions) error {
	ms, ok := muxStates[o.State]
	if !ok {
		return fmt.Errorf("unknown state %q; want running, blocked or finished", o.State)
	}
	t, err := a.resolveTask(ctx, o.Topic)
	if err != nil {
		return err
	}
	if err := a.writeStatus(ctx, t, o.State, o.Message, SourceCLI); err != nil {
		return err
	}
	if current, err := a.Mux.CurrentSession(ctx); err == nil && current == t.Session {
		a.setStatus(ctx, ms, o.Message)
	}
	return nil
}

func (a *App) parentTopic(ctx context.Context) string {
	if topic := a.getenv(EnvTask); topic != "" {
		return topic
	}
	s, err := a.Mux.CurrentSession(ctx)
	if err != nil || s == "" {
		return ""
	}
	t, err := a.Tasks.BySession(ctx, s)
	if err != nil {
		return ""
	}
	return t.Topic
}
