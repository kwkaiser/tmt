package eventlog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/flock"
	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const (
	liveName  = "events.jsonl"
	seqName   = "events.seq"
	lockName  = "events.lock"
	segPrefix = "events-"
	segSuffix = ".jsonl"

	DefaultSegmentSize = 4 << 20
	DefaultMaxSize     = 32 << 20
	DefaultMaxAge      = 30 * 24 * time.Hour
	DefaultPoll        = 250 * time.Millisecond
)

type Log struct {
	Dir         string
	SegmentSize int64
	MaxSize     int64
	MaxAge      time.Duration
	Poll        time.Duration
	Now         func() time.Time
}

var _ tmt.EventLog = (*Log)(nil)

func New(dir string) *Log {
	return &Log{
		Dir:         dir,
		SegmentSize: DefaultSegmentSize,
		MaxSize:     DefaultMaxSize,
		MaxAge:      DefaultMaxAge,
		Poll:        DefaultPoll,
		Now:         time.Now,
	}
}

func (l *Log) path(name string) string {
	return filepath.Join(l.Dir, name)
}

func (l *Log) now() time.Time {
	if l.Now == nil {
		return time.Now()
	}
	return l.Now()
}

func (l *Log) lock() (*flock.Lock, error) {
	return flock.Acquire(l.path(lockName))
}

func (l *Log) Append(ctx context.Context, e tmt.Event) (tmt.Event, error) {
	lk, err := l.lock()
	if err != nil {
		return e, err
	}
	defer lk.Release()

	seq, err := l.lastSeq()
	if err != nil {
		return e, err
	}
	e.Seq = seq + 1
	line, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	line = append(line, '\n')
	if err := l.rotateIfFull(); err != nil {
		return e, err
	}
	if err := taskfiles.WriteAtomic(l.path(seqName), []byte(strconv.FormatUint(e.Seq, 10)+"\n"), 0o644); err != nil {
		return e, err
	}
	f, err := os.OpenFile(l.path(liveName), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return e, err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return e, err
	}
	return e, f.Close()
}

func (l *Log) Last(ctx context.Context) (uint64, error) {
	lk, err := l.lock()
	if err != nil {
		return 0, err
	}
	defer lk.Release()
	return l.lastSeq()
}

func (l *Log) lastSeq() (uint64, error) {
	data, err := os.ReadFile(l.path(seqName))
	if err == nil {
		if n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil {
			return n, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	files, err := l.files()
	if err != nil {
		return 0, err
	}
	for i := len(files) - 1; i >= 0; i-- {
		if n, ok := lastSeqIn(files[i].path); ok {
			return n, nil
		}
	}
	return 0, nil
}

type file struct {
	path  string
	first uint64
	live  bool
}

func (l *Log) segments() ([]file, error) {
	entries, err := os.ReadDir(l.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var segs []file
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, segPrefix) || !strings.HasSuffix(name, segSuffix) {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, segPrefix), segSuffix), 10, 64)
		if err != nil {
			continue
		}
		segs = append(segs, file{path: l.path(name), first: n})
	}
	slices.SortFunc(segs, func(a, b file) int {
		switch {
		case a.first < b.first:
			return -1
		case a.first > b.first:
			return 1
		}
		return 0
	})
	return segs, nil
}

func (l *Log) files() ([]file, error) {
	segs, err := l.segments()
	if err != nil {
		return nil, err
	}
	live := file{path: l.path(liveName), live: true}
	if n, ok := firstSeqIn(live.path); ok {
		live.first = n
	}
	return append(segs, live), nil
}

func segmentName(first uint64) string {
	return fmt.Sprintf("%s%020d%s", segPrefix, first, segSuffix)
}

func (l *Log) rotateIfFull() error {
	if l.SegmentSize <= 0 {
		return nil
	}
	live := l.path(liveName)
	fi, err := os.Stat(live)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Size() < l.SegmentSize {
		return nil
	}
	first, ok := firstSeqIn(live)
	if !ok {
		return nil
	}
	if err := os.Rename(live, l.path(segmentName(first))); err != nil {
		return err
	}
	return l.prune()
}

func (l *Log) Prune(ctx context.Context) error {
	lk, err := l.lock()
	if err != nil {
		return err
	}
	defer lk.Release()
	return l.prune()
}

func (l *Log) prune() error {
	segs, err := l.segments()
	if err != nil {
		return err
	}
	type sized struct {
		path string
		size int64
		mod  time.Time
	}
	var all []sized
	var total int64
	for _, s := range segs {
		fi, err := os.Stat(s.path)
		if err != nil {
			continue
		}
		all = append(all, sized{path: s.path, size: fi.Size(), mod: fi.ModTime()})
		total += fi.Size()
	}
	cutoff := time.Time{}
	if l.MaxAge > 0 {
		cutoff = l.now().Add(-l.MaxAge)
	}
	for _, s := range all {
		tooBig := l.MaxSize > 0 && total > l.MaxSize
		tooOld := !cutoff.IsZero() && s.mod.Before(cutoff)
		if !tooBig && !tooOld {
			continue
		}
		if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		total -= s.size
	}
	return nil
}

type cursor struct {
	f      *os.File
	off    int64
	first  uint64
	isLive bool
}

func (l *Log) open(since uint64) ([]*cursor, error) {
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return nil, err
	}
	lk, err := l.lock()
	if err != nil {
		return nil, err
	}
	defer lk.Release()
	files, err := l.files()
	if err != nil {
		return nil, err
	}
	var cs []*cursor
	for i, fl := range files {
		if !fl.live && i+1 < len(files) && files[i+1].first != 0 && files[i+1].first <= since+1 {
			continue
		}
		var f *os.File
		if fl.live {
			f, err = os.OpenFile(fl.path, os.O_RDONLY|os.O_CREATE, 0o644)
		} else {
			f, err = os.Open(fl.path)
		}
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			for _, c := range cs {
				c.f.Close()
			}
			return nil, err
		}
		cs = append(cs, &cursor{f: f, first: fl.first, isLive: fl.live})
	}
	return cs, nil
}

func oldest(cs []*cursor) uint64 {
	for _, c := range cs {
		if c.first != 0 {
			return c.first
		}
	}
	return 0
}

func (l *Log) gap(since, first uint64) tmt.Event {
	return tmt.Event{
		V:      tmt.EventVersion,
		TS:     l.now().UTC(),
		Type:   tmt.EventLogGap,
		Source: "log",
		Data:   map[string]any{"requested": since, "oldest": first},
	}
}

func (l *Log) Read(ctx context.Context, since uint64, fn func(tmt.Event) error) (uint64, error) {
	cs, err := l.open(since)
	if err != nil {
		return since, err
	}
	defer func() {
		for _, c := range cs {
			c.f.Close()
		}
	}()
	return l.drainAll(since, cs, fn)
}

func (l *Log) drainAll(since uint64, cs []*cursor, fn func(tmt.Event) error) (uint64, error) {
	if first := oldest(cs); since > 0 && first > since+1 {
		if err := fn(l.gap(since, first)); err != nil {
			return since, err
		}
	}
	last := since
	for _, c := range cs {
		var err error
		if last, err = c.drain(last, fn); err != nil {
			return last, err
		}
	}
	return last, nil
}

func (c *cursor) drain(last uint64, fn func(tmt.Event) error) (uint64, error) {
	if _, err := c.f.Seek(c.off, io.SeekStart); err != nil {
		return last, err
	}
	r := bufio.NewReader(c.f)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			c.off += int64(len(line))
			var e tmt.Event
			if json.Unmarshal(bytes.TrimSpace(line), &e) == nil && e.Seq > last {
				last = e.Seq
				if err := fn(e); err != nil {
					return last, err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return last, nil
		}
		if err != nil {
			return last, err
		}
	}
}

func (l *Log) Follow(ctx context.Context, since uint64, fn func(tmt.Event) error) error {
	live, last, err := l.catchUp(since, fn)
	if err != nil {
		return err
	}
	defer func() { live.f.Close() }()
	poll := l.Poll
	if poll <= 0 {
		poll = DefaultPoll
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		if last, err = live.drain(last, fn); err != nil {
			return err
		}
		if rotated, err := l.rotated(live.f); err != nil || !rotated {
			continue
		}
		next, n, err := l.catchUp(last, fn)
		if err != nil {
			return err
		}
		live.f.Close()
		live, last = next, n
	}
}

func (l *Log) catchUp(since uint64, fn func(tmt.Event) error) (*cursor, uint64, error) {
	cs, err := l.open(since)
	if err != nil {
		return nil, since, err
	}
	sealed, live := cs[:len(cs)-1], cs[len(cs)-1]
	defer func() {
		for _, c := range sealed {
			c.f.Close()
		}
	}()
	last, err := l.drainAll(since, cs, fn)
	if err != nil {
		live.f.Close()
		return nil, last, err
	}
	return live, last, nil
}

func (l *Log) rotated(f *os.File) (bool, error) {
	cur, err := f.Stat()
	if err != nil {
		return false, err
	}
	now, err := os.Stat(l.path(liveName))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !os.SameFile(cur, now), nil
}

func firstSeqIn(path string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e struct {
			Seq uint64 `json:"seq"`
		}
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Seq > 0 {
			return e.Seq, true
		}
	}
	return 0, false
}

func lastSeqIn(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	lines := bytes.Split(bytes.TrimRight(data, "\n"), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var e struct {
			Seq uint64 `json:"seq"`
		}
		if json.Unmarshal(lines[i], &e) == nil && e.Seq > 0 {
			return e.Seq, true
		}
	}
	return 0, false
}
