package tmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const nudgeText = "You have a new tmt message (it should appear below; if it does not, run `tmt inbox`)."

type SendOptions struct {
	Topic   string
	From    string
	Text    string
	NoNudge bool
}

func (a *App) Send(ctx context.Context, o SendOptions) error {
	text := strings.TrimSpace(o.Text)
	if text == "" {
		return errors.New("message is empty")
	}
	if o.Topic == "" {
		return errors.New("pass the task to message with -t")
	}
	t, err := a.Tasks.ByTopic(ctx, o.Topic)
	if err != nil {
		return err
	}
	from := o.From
	if from == "" {
		from = a.parentTopic(ctx)
	}
	m, err := a.Tasks.Send(ctx, t, Message{From: from, Sent: a.now().UTC(), Text: text})
	if err != nil {
		return err
	}
	a.emit(ctx, t, EventMessageSent, SourceCLI, map[string]any{"id": m.ID, "from": from})
	if o.NoNudge {
		a.logf("queued %s for %s", m.ID, t.Topic)
		return nil
	}
	if nudged, why := a.nudge(ctx, t); nudged {
		a.logf("sent %s to %s and prompted its agent", m.ID, t.Topic)
	} else {
		a.logf("queued %s for %s; %s", m.ID, t.Topic, why)
	}
	return nil
}

func (a *App) nudge(ctx context.Context, t Task) (bool, string) {
	st, _, err := a.Tasks.Status(ctx, t)
	if err != nil {
		return false, err.Error()
	}
	switch st.Activity {
	case ActivityIdle:
	case ActivityWorking:
		return false, "the agent is working and will get it when its turn ends"
	case ActivityWaiting:
		return false, "the agent is waiting on a prompt and will get it once it continues"
	case ActivityExited:
		return false, "the agent has exited and will get it when the session is reopened"
	default:
		return false, "the agent's activity is unknown; it will get it at its next hook or `tmt inbox`"
	}
	live, err := a.Mux.HasSession(ctx, t.Session)
	if err != nil {
		return false, err.Error()
	}
	if !live {
		return false, "the session is not running; the agent will get it when the session is reopened"
	}
	if err := a.prompt(ctx, t, nudgeText); err != nil {
		return false, "could not prompt the agent: " + err.Error()
	}
	return true, ""
}

func (a *App) prompt(ctx context.Context, t Task, text string) error {
	id, ok, err := a.Mux.FindWindow(ctx, t.Session, rootWindow)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no %s window in %s", rootWindow, t.Session)
	}
	panes, err := a.Mux.Panes(ctx, id)
	if err != nil {
		return err
	}
	if len(panes) == 0 {
		return fmt.Errorf("no panes in the %s window of %s", rootWindow, t.Session)
	}
	return a.Mux.RunInPane(ctx, panes[0].ID, text)
}

type InboxOptions struct {
	Topic string
	Peek  bool
	JSON  bool
}

func (a *App) ShowInbox(ctx context.Context, o InboxOptions) error {
	t, err := a.resolveTask(ctx, o.Topic)
	if err != nil {
		return err
	}
	var msgs []Message
	if o.Peek {
		msgs, err = a.Tasks.Inbox(ctx, t)
	} else {
		msgs, err = a.Tasks.ClaimInbox(ctx, t)
		a.delivered(ctx, t, msgs, SourceCLI, "inbox")
	}
	if err != nil {
		return err
	}
	if o.JSON {
		if msgs == nil {
			msgs = []Message{}
		}
		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")
		return enc.Encode(msgs)
	}
	if len(msgs) == 0 {
		a.logf("no messages")
		return nil
	}
	_, err = fmt.Fprint(a.Out, formatMessages(msgs))
	return err
}

func (a *App) delivered(ctx context.Context, t Task, msgs []Message, source, via string) {
	for _, m := range msgs {
		a.emit(ctx, t, EventMessageDelivered, source, map[string]any{"id": m.ID, "from": m.From, "via": via})
	}
}

func formatMessages(msgs []Message) string {
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n")
		}
		from := m.From
		if from == "" {
			from = "the user"
		}
		fmt.Fprintf(&b, "Message from %s via tmt (%s):\n%s\n", from, m.Sent.Local().Format("2006-01-02 15:04"), m.Text)
	}
	return b.String()
}

func (a *App) claimInbox(ctx context.Context, t Task, source, via string) string {
	msgs, err := a.Tasks.ClaimInbox(ctx, t)
	if err != nil {
		a.warnf("%v", err)
	}
	if len(msgs) == 0 {
		return ""
	}
	a.delivered(ctx, t, msgs, source, via)
	return formatMessages(msgs)
}
