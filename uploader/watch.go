package uploader

import (
	"context"
	"os"
	"time"
)

// Watcher polls a set of files and reports when one has changed and stopped changing.
//
// WoW rewrites SavedVariables on /reload and logout. A large file takes a moment to write,
// so a change is only reported once size and modification time are the same on two polls
// in a row; that avoids reading a half-written file. Polling (rather than OS file events)
// works the same on macOS and Windows and survives the game replacing the file.
type Watcher struct {
	Find     func() ([]string, error) // re-run each poll: files may appear after the first /reload
	Interval time.Duration
	Stat     func(string) (os.FileInfo, error) // os.Stat; replaceable in tests

	seen    map[string]stamp // last state we acted on
	pending map[string]stamp // changed, waiting to settle
}

type stamp struct {
	size int64
	mod  time.Time
}

// Poll checks the files once and returns those that changed and have settled.
// On the very first poll every existing file counts as changed, so watch mode starts
// with a full upload.
func (w *Watcher) Poll() ([]string, error) {
	if w.Stat == nil {
		w.Stat = os.Stat
	}
	files, err := w.Find()
	if err != nil {
		return nil, err
	}
	first := w.seen == nil
	if first {
		w.seen, w.pending = map[string]stamp{}, map[string]stamp{}
	}
	var ready []string
	for _, f := range files {
		info, err := w.Stat(f)
		if err != nil {
			continue // briefly missing while the game replaces it
		}
		now := stamp{info.Size(), info.ModTime()}
		if first {
			w.seen[f] = now
			ready = append(ready, f)
			continue
		}
		if prev, ok := w.seen[f]; ok && prev == now {
			delete(w.pending, f)
			continue
		}
		if p, ok := w.pending[f]; ok && p == now {
			delete(w.pending, f)
			w.seen[f] = now
			ready = append(ready, f)
			continue
		}
		w.pending[f] = now // first sighting of this version: wait one more poll
	}
	return ready, nil
}

// Run calls onReady for settled changes until ctx ends. onReady errors are the caller's to
// report; if it returns retry=true the files are offered again after the next interval.
func (w *Watcher) Run(ctx context.Context, onReady func(files []string) (retry bool)) error {
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	var again []string
	for {
		ready, err := w.Poll()
		if err != nil {
			return err
		}
		ready = union(ready, again)
		again = nil
		if len(ready) > 0 && onReady(ready) {
			again = ready
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func union(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range append(a, b...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
