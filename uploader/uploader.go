// Package uploader sends snapshots to an AZDAQ server and, in watch mode, re-sends
// whenever the game rewrites its SavedVariables files.
package uploader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/azdaq/azdaq-sync/model"
)

// ErrBadToken means the server rejected the upload token; retrying will not help.
var ErrBadToken = errors.New("the server rejected the upload token")

// Client uploads snapshots and remembers which ones the server already has, so a watch
// loop that re-reads a file with 12 saved scans only sends the new ones.
type Client struct {
	Server string // e.g. https://www.azdaq.cn
	Token  string
	HTTP   *http.Client
	sent   map[string]bool
}

// Stats summarises one Upload call.
type Stats struct {
	New, Duplicate, Skipped, Failed int
	Errors                          []string
}

func (s Stats) String() string {
	return fmt.Sprintf("%d new, %d already there, %d failed", s.New, s.Duplicate, s.Failed)
}

func New(server, token string) *Client {
	return &Client{Server: strings.TrimRight(server, "/"), Token: token,
		HTTP: &http.Client{Timeout: 60 * time.Second}, sent: map[string]bool{}}
}

// Upload sends every snapshot the server is not known to have. It stops early on
// ErrBadToken or when the server cannot be reached; snapshots not sent are tried again
// on the next call.
func (c *Client) Upload(ctx context.Context, snaps []model.Snapshot) (Stats, error) {
	var st Stats
	for _, s := range snaps {
		key := sentKey(s)
		if c.sent[key] {
			st.Skipped++
			continue
		}
		code, msg, err := c.post(ctx, s)
		switch {
		case err != nil:
			return st, fmt.Errorf("cannot reach %s: %w", c.Server, err)
		case code == http.StatusUnauthorized:
			return st, ErrBadToken
		case code == http.StatusCreated:
			st.New++
			c.sent[key] = true
		case code == http.StatusOK: // duplicate: the server still stores any new item names
			st.Duplicate++
			c.sent[key] = true
		case code >= 500 || code == http.StatusTooManyRequests:
			return st, fmt.Errorf("server busy or failing (HTTP %d %s); will retry", code, msg)
		default: // 4xx: this snapshot is invalid; do not resend it forever
			st.Failed++
			c.sent[key] = true
			st.Errors = append(st.Errors, fmt.Sprintf("%s: HTTP %d %s", s.ID, code, msg))
		}
	}
	return st, nil
}

// sentKey changes when a snapshot gains item names or tooltips (the addon fills them in
// after the scan), so the snapshot is sent again and the server can store them.
func sentKey(s model.Snapshot) string {
	tips := 0
	for _, m := range s.Meta {
		if len(m.Tooltip) > 0 {
			tips++
		}
	}
	return s.ID + "|" + strconv.Itoa(len(s.Meta)) + "|" + strconv.Itoa(tips)
}

func (c *Client) post(ctx context.Context, s model.Snapshot) (int, string, error) {
	body, err := json.Marshal(s)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Server+"/api/upload", bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Upload-Token", c.Token)
	req.Header.Set("User-Agent", "azdaq-import")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	var out struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out.Error, nil
}
