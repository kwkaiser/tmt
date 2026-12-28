package tmt

import (
	"context"
	"time"
)

func (a *App) recordStatus(ctx context.Context, t Task, s AgentState, msg string) {
	if !a.muxEnabled() {
		return
	}
	next := TaskStatus{State: s, Message: msg, Updated: a.now()}
	if err := a.Tasks.SetStatus(ctx, t, next); err != nil {
		a.warnf("%v", err)
	}
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}
