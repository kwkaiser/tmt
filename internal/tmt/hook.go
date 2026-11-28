package tmt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	awaitingPermission = "awaiting permission"
	permissionPrompt   = "permission_prompt"
)

type hookInput struct {
	Cwd              string `json:"cwd"`
	AgentID          string `json:"agent_id"`
	Source           string `json:"source"`
	Reason           string `json:"reason"`
	NotificationType string `json:"notification_type"`
	Message          string `json:"message"`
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
		a.setActivity(ctx, t, ActivityIdle, "session_"+orDefault(in.Source, "startup"), source)
		out.context(event, a.claimInbox(ctx, t, source, "context"))
	case "UserPromptSubmit":
		a.setActivity(ctx, t, ActivityWorking, "prompt", source)
		out.context(event, a.claimInbox(ctx, t, source, "context"))
	case "PostToolUse":
		a.setActivity(ctx, t, ActivityWorking, "tool", source)
		out.context(event, a.claimInbox(ctx, t, source, "context"))
	case "Notification":
		switch kind := notificationKind(in); kind {
		case permissionPrompt, "elicitation_dialog":
			a.setActivity(ctx, t, ActivityWaiting, kind, source)
		case "idle_prompt":
			a.setActivity(ctx, t, ActivityIdle, kind, source)
		}
	case "PermissionRequest":
		a.setActivity(ctx, t, ActivityWaiting, permissionPrompt, source)
	case "Stop":
		if msg := a.claimInbox(ctx, t, source, "stop_hook"); msg != "" {
			out.Decision, out.Reason = "block", msg
		} else {
			a.setActivity(ctx, t, ActivityIdle, "turn_ended", source)
		}
	case "SessionEnd":
		a.setActivity(ctx, t, ActivityExited, orDefault(in.Reason, "exit"), source)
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

func notificationKind(in hookInput) string {
	if in.NotificationType != "" {
		return in.NotificationType
	}
	msg := strings.ToLower(in.Message)
	switch {
	case strings.Contains(msg, "permission"):
		return permissionPrompt
	case strings.Contains(msg, "waiting for your input"):
		return "idle_prompt"
	}
	return ""
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (a *App) setActivity(ctx context.Context, t Task, act Activity, reason, source string) {
	if err := a.updateActivity(ctx, t, act, reason, source); err != nil {
		a.warnf("%v", err)
	}
}

func (a *App) updateActivity(ctx context.Context, t Task, act Activity, reason, source string) error {
	prev, _, err := a.Tasks.Status(ctx, t)
	if err != nil {
		return err
	}
	if prev.Activity == act && (act != ActivityWaiting || prev.ActivityReason == reason) {
		return nil
	}
	next := prev
	next.Activity, next.ActivityReason, next.ActivityAt = act, reason, a.now()
	switch {
	case act == ActivityWaiting && reason == permissionPrompt && prev.State == StateRunning:
		next.State, next.Message, next.Updated, next.Auto = StateBlocked, awaitingPermission, a.now(), true
	case act != ActivityWaiting && prev.Auto && prev.State == StateBlocked:
		next.State, next.Message, next.Updated, next.Auto = StateRunning, "", a.now(), false
	}
	if err := a.Tasks.SetStatus(ctx, t, next); err != nil {
		return err
	}
	a.emit(ctx, t, EventAgentActivity, source, map[string]any{"activity": act, "prev": prev.Activity, "reason": reason})
	if next.State != prev.State {
		data := map[string]any{"state": next.State, "prev": prev.State, "auto": true}
		if next.Message != "" {
			data["message"] = next.Message
		}
		a.emit(ctx, t, EventStatusChanged, source, data)
		if ms, ok := muxStates[next.State]; ok {
			a.setStatus(ctx, ms, next.Message)
		}
	}
	return nil
}
