package uploader

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/azdaq/azdaq-sync/model"
)

// fakeServer behaves like /api/upload: 201 new, 200 duplicate, 401 bad token, 422 invalid.
type fakeServer struct {
	mu       sync.Mutex
	got      map[string]bool
	calls    int
	failNext int // respond 503 this many times
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if r.Header.Get("X-Upload-Token") != "good" {
		w.WriteHeader(401)
		return
	}
	if f.failNext > 0 {
		f.failNext--
		w.WriteHeader(503)
		return
	}
	var s model.Snapshot
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &s)
	switch {
	case s.Market == "":
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"error":"mk (market) is required"}`))
	case f.got[s.ID]:
		w.WriteHeader(200)
	default:
		f.got[s.ID] = true
		w.WriteHeader(201)
	}
}

func snap(id string) model.Snapshot { return model.Snapshot{ID: id, Market: "m"} }

func TestUploadSkipsWhatTheServerHas(t *testing.T) {
	fs := &fakeServer{got: map[string]bool{"old": true}}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	c := New(srv.URL+"/", "good")
	ctx := context.Background()

	st, err := c.Upload(ctx, []model.Snapshot{snap("old"), snap("a"), snap("b"), {ID: "bad"}})
	if err != nil || st.New != 2 || st.Duplicate != 1 || st.Failed != 1 || len(st.Errors) != 1 {
		t.Fatalf("first upload: %+v %v", st, err)
	}
	calls := fs.calls
	st, _ = c.Upload(ctx, []model.Snapshot{snap("old"), snap("a"), snap("b"), {ID: "bad"}, snap("c")})
	if st.New != 1 || st.Skipped != 4 || fs.calls != calls+1 {
		t.Errorf("second upload should only send the new snapshot: %+v, %d calls", st, fs.calls-calls)
	}
}

func TestUploadErrors(t *testing.T) {
	fs := &fakeServer{got: map[string]bool{}, failNext: 1}
	srv := httptest.NewServer(fs)
	c := New(srv.URL, "good")
	if _, err := c.Upload(context.Background(), []model.Snapshot{snap("a")}); err == nil {
		t.Error("503 should pause the upload")
	}
	if st, err := c.Upload(context.Background(), []model.Snapshot{snap("a")}); err != nil || st.New != 1 {
		t.Errorf("retry after 503: %+v %v", st, err)
	}
	if _, err := New(srv.URL, "bad").Upload(context.Background(), []model.Snapshot{snap("x")}); !errors.Is(err, ErrBadToken) {
		t.Errorf("bad token: %v", err)
	}
	srv.Close()
	if _, err := c.Upload(context.Background(), []model.Snapshot{snap("z")}); err == nil {
		t.Error("unreachable server should return an error")
	}
}

// fakeInfo lets the watcher test control size and mtime precisely.
type fakeInfo struct {
	os.FileInfo
	size int64
	mod  time.Time
}

func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) ModTime() time.Time { return f.mod }

func TestWatcherWaitsForTheFileToSettle(t *testing.T) {
	state := map[string]fakeInfo{"a.lua": {size: 10, mod: time.Unix(1, 0)}}
	files := []string{"a.lua"}
	w := &Watcher{
		Find: func() ([]string, error) { return files, nil },
		Stat: func(p string) (os.FileInfo, error) {
			if fi, ok := state[p]; ok {
				return fi, nil
			}
			return nil, os.ErrNotExist
		},
	}
	poll := func() []string {
		r, err := w.Poll()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := poll(); len(r) != 1 {
		t.Fatalf("first poll uploads existing files, got %v", r)
	}
	if r := poll(); len(r) != 0 {
		t.Errorf("unchanged file reported: %v", r)
	}
	state["a.lua"] = fakeInfo{size: 50, mod: time.Unix(2, 0)} // game starts writing
	if r := poll(); len(r) != 0 {
		t.Errorf("changing file reported too early: %v", r)
	}
	state["a.lua"] = fakeInfo{size: 90, mod: time.Unix(3, 0)} // still writing
	if r := poll(); len(r) != 0 {
		t.Errorf("still-changing file reported: %v", r)
	}
	if r := poll(); len(r) != 1 { // same as last poll: settled
		t.Errorf("settled file not reported: %v", r)
	}
	if r := poll(); len(r) != 0 {
		t.Errorf("reported twice: %v", r)
	}
	// A file that appears later (first /reload after installing the addon).
	files = append(files, "b.lua")
	state["b.lua"] = fakeInfo{size: 5, mod: time.Unix(4, 0)}
	if r := poll(); len(r) != 0 {
		t.Errorf("new file reported before settling: %v", r)
	}
	if r := poll(); len(r) != 1 || r[0] != "b.lua" {
		t.Errorf("new file: %v", r)
	}
	// A file briefly missing while the game replaces it is not an error.
	delete(state, "a.lua")
	if _, err := w.Poll(); err != nil {
		t.Errorf("missing file: %v", err)
	}
}

func TestWatcherRunRetriesAndStops(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "AZDAQ.lua")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &Watcher{Find: func() ([]string, error) { return []string{f}, nil }, Interval: 5 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	calls := 0
	_ = w.Run(ctx, func(files []string) bool {
		calls++
		if calls == 1 {
			return true // e.g. server down: offer the same files again
		}
		cancel()
		return false
	})
	if calls != 2 {
		t.Errorf("onReady called %d times, want 2 (initial + retry)", calls)
	}
}

func TestUploadResendsWhenNamesWereAdded(t *testing.T) {
	fs := &fakeServer{got: map[string]bool{}}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	c := New(srv.URL, "good")
	s := snap("a")
	if st, _ := c.Upload(context.Background(), []model.Snapshot{s}); st.New != 1 {
		t.Fatalf("first: %+v", st)
	}
	if st, _ := c.Upload(context.Background(), []model.Snapshot{s}); st.Skipped != 1 {
		t.Errorf("unchanged snapshot should be skipped: %+v", st)
	}
	s.Meta = map[string]model.ItemMeta{"14047": {Name: "符文布", Quality: 1}}
	if st, _ := c.Upload(context.Background(), []model.Snapshot{s}); st.Duplicate != 1 {
		t.Errorf("snapshot with new names must be sent again: %+v", st)
	}
	s.Meta = map[string]model.ItemMeta{"14047": {Name: "符文布", Quality: 1, Tooltip: []model.TooltipLine{{Left: "符文布"}}}}
	if st, _ := c.Upload(context.Background(), []model.Snapshot{s}); st.Duplicate != 1 {
		t.Errorf("snapshot with a new tooltip must be sent again: %+v", st)
	}
}
