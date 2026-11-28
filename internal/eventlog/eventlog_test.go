package eventlog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func newLog(t *testing.T) *Log {
	t.Helper()
	l := New(filepath.Join(t.TempDir(), ".tmt"))
	l.Poll = 10 * time.Millisecond
	return l
}

func appendN(t *testing.T, l *Log, n int) {
	t.Helper()
	for range n {
		if _, err := l.Append(context.Background(), tmt.Event{Type: tmt.EventStatusChanged, Topic: "x", Data: map[string]any{"pad": strings.Repeat("a", 100)}}); err != nil {
			t.Fatal(err)
		}
	}
}

func readAll(t *testing.T, l *Log, since uint64) []tmt.Event {
	t.Helper()
	var got []tmt.Event
	if _, err := l.Read(context.Background(), since, func(e tmt.Event) error {
		got = append(got, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func seqs(events []tmt.Event) []uint64 {
	out := make([]uint64, len(events))
	for i, e := range events {
		out[i] = e.Seq
	}
	return out
}

func TestAppendAssignsSequentialSeqs(t *testing.T) {
	l := newLog(t)
	appendN(t, l, 3)
	got := seqs(readAll(t, l, 0))
	if len(got) != 3 || got[0] != 1 || got[2] != 3 {
		t.Fatalf("seqs = %v", got)
	}
	if got := seqs(readAll(t, l, 2)); len(got) != 1 || got[0] != 3 {
		t.Fatalf("since 2 = %v", got)
	}
	last, err := l.Last(context.Background())
	if err != nil || last != 3 {
		t.Fatalf("Last = %d, %v", last, err)
	}
}

func TestConcurrentAppendsKeepUniqueSeqs(t *testing.T) {
	l := newLog(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { appendN(t, l, 10) })
	}
	wg.Wait()
	got := seqs(readAll(t, l, 0))
	if len(got) != 80 {
		t.Fatalf("got %d events", len(got))
	}
	for i, s := range got {
		if s != uint64(i+1) {
			t.Fatalf("seq[%d] = %d", i, s)
		}
	}
}

func TestSeqRecoversFromLog(t *testing.T) {
	l := newLog(t)
	appendN(t, l, 2)
	if err := os.Remove(filepath.Join(l.Dir, seqName)); err != nil {
		t.Fatal(err)
	}
	appendN(t, l, 1)
	if got := seqs(readAll(t, l, 0)); got[2] != 3 {
		t.Fatalf("seqs = %v", got)
	}
}

func TestRotationKeepsEventsReadable(t *testing.T) {
	l := newLog(t)
	l.SegmentSize = 1000
	appendN(t, l, 30)
	segs, err := l.segments()
	if err != nil || len(segs) < 2 {
		t.Fatalf("segments = %v, %v", segs, err)
	}
	got := seqs(readAll(t, l, 0))
	if len(got) != 30 || got[29] != 30 {
		t.Fatalf("seqs = %v", got)
	}
	if got := seqs(readAll(t, l, 25)); len(got) != 5 || got[0] != 26 {
		t.Fatalf("since 25 = %v", got)
	}
}

func TestPruneBySizeReportsGap(t *testing.T) {
	l := newLog(t)
	l.SegmentSize = 1000
	l.MaxSize = 2000
	appendN(t, l, 60)
	got := readAll(t, l, 1)
	if len(got) == 0 || got[0].Type != tmt.EventLogGap {
		t.Fatalf("first event = %+v; want a gap", got)
	}
	if got[0].Data["requested"] != uint64(1) {
		t.Fatalf("gap = %+v", got[0].Data)
	}
	if last := got[len(got)-1].Seq; last != 60 {
		t.Fatalf("last seq = %d", last)
	}
	if all := readAll(t, l, 0); all[0].Type == tmt.EventLogGap {
		t.Fatal("reading from the start should not report a gap")
	}
}

func TestPruneByAge(t *testing.T) {
	l := newLog(t)
	l.SegmentSize = 1000
	appendN(t, l, 20)
	segs, err := l.segments()
	if err != nil || len(segs) == 0 {
		t.Fatalf("segments = %v, %v", segs, err)
	}
	old := time.Now().Add(-60 * 24 * time.Hour)
	if err := os.Chtimes(segs[0].path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := l.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(segs[0].path); !os.IsNotExist(err) {
		t.Fatalf("old segment still present: %v", err)
	}
}

func TestFollowAcrossRotation(t *testing.T) {
	l := newLog(t)
	l.SegmentSize = 1000
	appendN(t, l, 3)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	var got []uint64
	done := make(chan error, 1)
	go func() {
		done <- l.Follow(ctx, 3, func(e tmt.Event) error {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, e.Seq)
			if e.Seq == 40 {
				cancel()
			}
			return nil
		})
	}()
	time.Sleep(30 * time.Millisecond)
	appendN(t, l, 37)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 37 || got[0] != 4 || got[36] != 40 {
		t.Fatalf("followed = %v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] != got[i-1]+1 {
			t.Fatalf("followed out of order: %v", got)
		}
	}
}
