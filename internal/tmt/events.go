package tmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

var (
	ErrTimeout       = errors.New("timed out")
	ErrTaskRemoved   = errors.New("task was removed")
	ErrEventsOff     = errors.New("the event log is disabled (events.max_size is 0)")
	errStopFollowing = errors.New("stop")
)

type EventsOptions struct {
	Topics   []string
	Children bool
	Types    []string
	Since    uint64
	HasSince bool
	Follow   bool
	JSON     bool
}

type eventFilter struct {
	topics map[string]bool
	parent string
	types  []string
}

func (f eventFilter) match(e Event) bool {
	if e.Type == EventLogGap {
		return true
	}
	if len(f.topics) > 0 && !f.topics[e.Topic] {
		return false
	}
	if f.parent != "" && e.Parent != f.parent {
		return false
	}
	if len(f.types) == 0 {
		return true
	}
	for _, t := range f.types {
		if prefix, ok := strings.CutSuffix(t, "*"); ok {
			if strings.HasPrefix(string(e.Type), prefix) {
				return true
			}
		} else if string(e.Type) == t {
			return true
		}
	}
	return false
}

func splitList(values []string) []string {
	var out []string
	for _, v := range values {
		for p := range strings.SplitSeq(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func (a *App) ShowEvents(ctx context.Context, o EventsOptions) error {
	if a.Events == nil {
		return ErrEventsOff
	}
	f := eventFilter{types: splitList(o.Types)}
	if topics := splitList(o.Topics); len(topics) > 0 {
		f.topics = map[string]bool{}
		for _, t := range topics {
			f.topics[t] = true
		}
	}
	if o.Children {
		t, err := a.resolveTask(ctx, "")
		if err != nil {
			return err
		}
		f.parent = t.Topic
	}
	show := func(e Event) error {
		if !f.match(e) {
			return nil
		}
		return a.printEvent(e, o.JSON)
	}
	since := o.Since
	if o.Follow && !o.HasSince {
		last, err := a.Events.Last(ctx)
		if err != nil {
			return err
		}
		since = last
	}
	if !o.Follow {
		_, err := a.Events.Read(ctx, since, show)
		return err
	}
	stop := a.startReconciler(ctx)
	defer stop()
	return a.Events.Follow(ctx, since, show)
}

func (a *App) printEvent(e Event, asJSON bool) error {
	if asJSON {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(a.Out, "%s\n", line)
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s #%d", e.TS.Local().Format("01-02 15:04:05"), e.Seq)
	if e.Topic != "" {
		fmt.Fprintf(&b, " %s", e.Topic)
	}
	fmt.Fprintf(&b, " %s", e.Type)
	for _, k := range slices.Sorted(maps.Keys(e.Data)) {
		fmt.Fprintf(&b, " %s=%s", k, formatValue(e.Data[k]))
	}
	_, err := fmt.Fprintln(a.Out, b.String())
	return err
}

func formatValue(v any) string {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	default:
		data, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		s = string(data)
	}
	if s == "" || strings.ContainsAny(s, " \t\"") {
		return fmt.Sprintf("%q", s)
	}
	return s
}

type WaitOptions struct {
	Topic   string
	Until   []string
	Timeout time.Duration
}

var defaultUntil = []string{string(StateFinished), string(StateBlocked)}

func (a *App) Wait(ctx context.Context, o WaitOptions) error {
	if a.Events == nil {
		return ErrEventsOff
	}
	until := splitList(o.Until)
	if len(until) == 0 {
		until = defaultUntil
	}
	want := map[string]bool{}
	for _, u := range until {
		want[u] = true
	}
	t, err := a.resolveTask(ctx, o.Topic)
	if err != nil {
		return err
	}
	since, err := a.Events.Last(ctx)
	if err != nil {
		return err
	}
	st, ok, err := a.Tasks.Status(ctx, t)
	if err != nil {
		return err
	}
	if ok && (want[string(st.State)] || want[string(st.Activity)]) {
		return a.printCurrent(t, st)
	}
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	stop := a.startReconciler(ctx)
	defer stop()
	var result error
	err = a.Events.Follow(ctx, since, func(e Event) error {
		if e.Topic != t.Topic {
			return nil
		}
		switch e.Type {
		case EventStatusChanged:
			if s, _ := e.Data["state"].(string); want[s] {
				return a.stopWith(e)
			}
		case EventAgentActivity:
			if s, _ := e.Data["activity"].(string); want[s] {
				return a.stopWith(e)
			}
		case EventTaskRemoved:
			if err := a.printEvent(e, true); err != nil {
				return err
			}
			if !want["removed"] {
				result = ErrTaskRemoved
			}
			return errStopFollowing
		}
		return nil
	})
	switch {
	case errors.Is(err, errStopFollowing):
		return result
	case err != nil:
		return err
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ErrTimeout
	}
	return ctx.Err()
}

func (a *App) stopWith(e Event) error {
	if err := a.printEvent(e, true); err != nil {
		return err
	}
	return errStopFollowing
}

func (a *App) printCurrent(t Task, st TaskStatus) error {
	out := map[string]any{"topic": t.Topic, "state": st.State}
	if st.Activity != "" {
		out["activity"] = st.Activity
	}
	if st.Message != "" {
		out["message"] = st.Message
	}
	line, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(a.Out, "%s\n", line)
	return err
}
