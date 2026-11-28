package tmt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type hookInput struct {
	Cwd     string `json:"cwd"`
	AgentID string `json:"agent_id"`
}

type hookOutput struct {
	Decision           string              `json:"decision,omitempty"`
	Reason             string              `json:"reason,omitempty"`
	HookSpecificOutput *hookSpecificOutput `json:"hookSpecificOutput,omitempty"`
}

type hookSpecificOutput struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

func (a *App) hookTask(ctx context.Context, in hookInput) (Task, error) {
	if dir := a.getenv(EnvDir); dir != "" {
		if t, err := a.Tasks.Containing(ctx, dir); err == nil {
			return t, nil
		}
	}
	if topic := a.getenv(EnvTask); topic != "" {
		if t, err := a.Tasks.ByTopic(ctx, topic); err == nil {
			return t, nil
		}
	}
	if in.Cwd != "" {
		return a.Tasks.Containing(ctx, in.Cwd)
	}
	return Task{}, ErrTaskNotFound
}

func (a *App) Hook(ctx context.Context, agent, event string, stdin io.Reader) error {
	var in hookInput
	if data, err := io.ReadAll(stdin); err == nil && len(strings.TrimSpace(string(data))) > 0 {
		_ = json.Unmarshal(data, &in)
	}
	if in.AgentID != "" {
		return nil
	}
	t, err := a.hookTask(ctx, in)
	if errors.Is(err, ErrTaskNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	source := "hook:" + agent
	var out hookOutput
	switch event {
	case "SessionStart":
		a.setActivity(ctx, t, ActivityIdle, source)
		out.context(event, a.claimInbox(ctx, t, source, "context"))
	case "UserPromptSubmit":
		a.setActivity(ctx, t, ActivityWorking, source)
		out.context(event, a.claimInbox(ctx, t, source, "context"))
	case "Stop":
		if msg := a.claimInbox(ctx, t, source, "stop_hook"); msg != "" {
			out.Decision, out.Reason = "block", msg
		} else {
			a.setActivity(ctx, t, ActivityIdle, source)
		}
	case "SessionEnd":
		a.setActivity(ctx, t, ActivityExited, source)
	default:
		return nil
	}
	if out == (hookOutput{}) {
		if event == "Stop" {
			_, err := io.WriteString(a.Out, "{}\n")
			return err
		}
		return nil
	}
	return json.NewEncoder(a.Out).Encode(out)
}

func (o *hookOutput) context(event, text string) {
	if text == "" {
		return
	}
	o.HookSpecificOutput = &hookSpecificOutput{HookEventName: event, AdditionalContext: text}
}

func (a *App) setActivity(ctx context.Context, t Task, act Activity, source string) {
	prev, _, err := a.Tasks.Status(ctx, t)
	if err != nil {
		a.warnf("%v", err)
		return
	}
	if prev.Activity == act {
		return
	}
	next := prev
	next.Activity, next.ActivityAt = act, a.now()
	if err := a.Tasks.SetStatus(ctx, t, next); err != nil {
		a.warnf("%v", err)
		return
	}
	a.emit(ctx, t, EventAgentActivity, source, map[string]any{"activity": act, "prev": prev.Activity})
}
