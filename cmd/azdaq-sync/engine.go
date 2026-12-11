package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/azdaq/azdaq-sync/gamedir"
	"github.com/azdaq/azdaq-sync/importer"
	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/release"
	"github.com/azdaq/azdaq-sync/uploader"
)

// Status values shown in the window and the tray.
const (
	statusNeedTerms = "need-terms" // 数据共享说明 not agreed to (yet, or since it changed)
	statusNeedLogin = "need-login" // no upload token yet, or the server rejected it
	statusNoGame    = "no-game"    // the game's WTF folder was not found
	statusPaused    = "paused"
	statusWatching  = "watching" // waiting for the game to save
	statusUploading = "uploading"
	statusRetrying  = "retrying" // upload failed (network or server); will try again
)

const watchInterval = 10 * time.Second

type logLine struct {
	T    int64  `json:"t"` // unix seconds
	Text string `json:"text"`
	Kind string `json:"kind"` // "", "ok", "warn", "bad"
}

type totals struct {
	New       int `json:"new"`
	Duplicate int `json:"duplicate"`
	Failed    int `json:"failed"`
}

// Engine watches the game's saved files and uploads new scans. All methods are safe to
// call from the window (HTTP handlers) and the tray at the same time.
type Engine struct {
	dir     string             // config folder
	openURL func(string) error // opens the default browser

	mu         sync.Mutex
	cfg        Config
	status     string
	message    string
	rejected   bool // the server said the token is wrong: wait for a new sign-in
	wtf        string
	files      []string
	lastUpload time.Time
	lastResult string
	sum        totals
	log        []logLine
	login      *pendingLogin
	client     *uploader.Client
	clientKey  string
	addon      addonInfo // the addon version the website offers (see addon.go)
	addonAt    time.Time
	app        release.Info // the build of this program the website offers (selfupdate.go)
	prices     pricesView   // what was last written into the addon's Data.lua (prices.go)

	wake chan struct{} // config changed, sign-in finished, "sync now"
}

func newEngine(dir string, cfg Config, openURL func(string) error) *Engine {
	return &Engine{dir: dir, cfg: cfg, openURL: openURL, status: statusNeedLogin, wake: make(chan struct{}, 1)}
}

func (e *Engine) config() Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// update changes the config under the lock, saves it and restarts the watch loop.
func (e *Engine) update(change func(*Config)) error {
	e.mu.Lock()
	change(&e.cfg)
	cfg := e.cfg
	e.mu.Unlock()
	err := saveConfig(e.dir, cfg)
	e.kick()
	return err
}

// kick makes the loop look at the config again now (also used by 立即同步).
func (e *Engine) kick() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) setStatus(status, message string) {
	e.mu.Lock()
	e.status, e.message = status, message
	e.mu.Unlock()
}

func (e *Engine) logf(kind, format string, a ...any) {
	e.mu.Lock()
	e.log = append(e.log, logLine{T: time.Now().Unix(), Text: fmt.Sprintf(format, a...), Kind: kind})
	if len(e.log) > 200 {
		e.log = e.log[len(e.log)-200:]
	}
	e.mu.Unlock()
}

// Run is the main loop; it returns when ctx ends.
func (e *Engine) Run(ctx context.Context) {
	for ctx.Err() == nil {
		e.mu.Lock()
		cfg, rejected := e.cfg, e.rejected
		e.mu.Unlock()
		switch {
		case cfg.Terms < termsVersion:
			e.setStatus(statusNeedTerms, "")
			e.wait(ctx, 0)
		case cfg.Token == "" || rejected:
			msg := ""
			if rejected {
				msg = "上传口令已失效（可能在网站上重新生成或删除了）。请重新登录。"
			}
			e.setStatus(statusNeedLogin, msg)
			e.wait(ctx, 0)
		case cfg.Paused:
			e.setStatus(statusPaused, "")
			e.wait(ctx, 0)
		default:
			wtf := cfg.WTF
			if wtf == "" {
				wtf = gamedir.Find()
			}
			if wtf == "" || !exists(wtf) {
				e.mu.Lock()
				e.wtf, e.files = "", nil
				e.mu.Unlock()
				e.setStatus(statusNoGame, "")
				e.wait(ctx, 30*time.Second) // the game may be installed later
				continue
			}
			e.watch(ctx, cfg, wtf)
		}
	}
}

// wait blocks until kick, ctx end, or (when d > 0) the timeout.
func (e *Engine) wait(ctx context.Context, d time.Duration) {
	var timeout <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-ctx.Done():
	case <-e.wake:
	case <-timeout:
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// watch uploads whenever the game saves, until the config changes or ctx ends.
func (e *Engine) watch(ctx context.Context, cfg Config, wtf string) {
	sub, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // a kick ends this watch; Run then starts a fresh one with the new config
		select {
		case <-e.wake:
			cancel()
		case <-sub.Done():
		}
	}()

	key := cfg.Server + "\x00" + cfg.Token
	e.mu.Lock()
	if e.client == nil || e.clientKey != key {
		e.client, e.clientKey = uploader.New(cfg.Server, cfg.Token), key
	}
	client := e.client
	e.wtf = wtf
	e.mu.Unlock()
	e.setStatus(statusWatching, "")

	w := &uploader.Watcher{Interval: watchInterval, Find: func() ([]string, error) {
		files, err := importer.FindFiles(wtf)
		if err == nil {
			e.mu.Lock()
			e.files = files
			e.mu.Unlock()
		}
		return files, err
	}}
	err := w.Run(sub, func(files []string) bool {
		e.setStatus(statusUploading, "")
		snaps := e.parse(files, cfg, true)
		if len(snaps) == 0 {
			e.setStatus(statusWatching, "")
			return false
		}
		st, err := client.Upload(sub, snaps)
		for _, msg := range st.Errors {
			e.logf("bad", "服务器没有接受：%s", msg)
		}
		e.mu.Lock()
		e.sum.New += st.New
		e.sum.Duplicate += st.Duplicate
		e.sum.Failed += st.Failed
		e.mu.Unlock()
		switch {
		case errors.Is(err, uploader.ErrBadToken):
			e.mu.Lock()
			e.rejected = true
			e.mu.Unlock()
			e.logf("bad", "服务器拒绝了上传口令，请重新登录。")
			cancel()
			return false
		case err != nil:
			if sub.Err() != nil { // we are stopping, not failing
				return false
			}
			e.logf("warn", "上传暂停：%s。稍后自动重试。", friendlyError(err))
			e.setStatus(statusRetrying, "连不上服务器或服务器正忙，稍后会自动重试。")
			return true
		}
		result := fmt.Sprintf("新上传 %d 次扫描", st.New)
		if st.New == 0 {
			result = "没有新的扫描（都已经上传过了）"
		}
		if st.Failed > 0 {
			result += fmt.Sprintf("，%d 次没有被接受", st.Failed)
		}
		e.mu.Lock()
		e.lastUpload, e.lastResult = time.Now(), result
		e.mu.Unlock()
		if st.New > 0 {
			e.logf("ok", "%s。", result)
		} else if st.Duplicate+st.Failed > 0 {
			e.logf("", "%s。", result)
		}
		e.setStatus(statusWatching, "")
		return false
	})
	if err != nil && sub.Err() == nil {
		e.logf("warn", "读取游戏数据文件夹出错：%v", err)
		e.setStatus(statusNoGame, "读取游戏数据文件夹出错："+err.Error())
		e.wait(ctx, 30*time.Second)
	}
}

// parse reads the saved files exactly the way an upload does.
func (e *Engine) parse(files []string, cfg Config, log bool) []model.Snapshot {
	_, tz := time.Now().Zone()
	opt := importer.Options{Salt: cfg.Salt, TZOffset: int64(tz), Now: time.Now()}
	return importer.ParseFiles(files, opt, func(file string, res importer.Result, err error) {
		if !log {
			return
		}
		if err != nil {
			e.logf("warn", "读不了 %s：%v", filepath.Base(file), err)
			return
		}
		for _, w := range res.Warnings {
			e.logf("warn", "%s：%s", filepath.Base(file), w)
		}
	})
}

func friendlyError(err error) string {
	s := err.Error()
	if i := strings.Index(s, ": "); i > 0 && strings.HasPrefix(s, "cannot reach") {
		return "连不上服务器"
	}
	return s
}

/* ---------- what the window shows ---------- */

type loginView struct {
	Code      string `json:"code"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
	Error     string `json:"error,omitempty"`
}

type stateView struct {
	App        string     `json:"app"`
	Version    string     `json:"version"`
	Server     string     `json:"server"`
	SourceURL  string     `json:"sourceUrl"`
	Status     string     `json:"status"`
	Message    string     `json:"message"`
	LoggedIn   bool       `json:"loggedIn"`
	TermsOK    bool       `json:"termsOk"` // the player agreed to the current 数据共享说明
	Username   string     `json:"username"`
	Name       string     `json:"name"` // game name from the character card ("" = none set)
	Login      *loginView `json:"login"`
	WTF        string     `json:"wtf"`        // folder in use ("" = not found)
	WTFSetting string     `json:"wtfSetting"` // what the user typed ("" = automatic)
	Files      []string   `json:"files"`
	Paused     bool       `json:"paused"`
	Autostart  *bool      `json:"autostart"` // null = not available on this system
	CanPick    bool       `json:"canPick"`   // a file dialog for Wow.exe is available
	GameApp    string     `json:"gameApp"`   // "Wow.exe", or what it is called on this system
	Tray       string     `json:"tray"`      // "系统托盘", or the menu bar
	Addon      addonView  `json:"addon"`
	Prices     pricesView `json:"prices"`
	Update     updateView `json:"update"`
	LastUpload int64      `json:"lastUpload"`
	LastResult string     `json:"lastResult"`
	Totals     totals     `json:"totals"`
	Log        []logLine  `json:"log"`
}

func (e *Engine) State() stateView {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := stateView{
		App: appName, Version: appVersion, Server: e.cfg.Server, SourceURL: sourceURL,
		Status: e.status, Message: e.message,
		LoggedIn: e.cfg.Token != "" && !e.rejected, Username: e.cfg.Username, Name: e.cfg.Name, TermsOK: e.cfg.Terms >= termsVersion,
		WTF: e.wtf, WTFSetting: e.cfg.WTF, Paused: e.cfg.Paused,
		LastResult: e.lastResult, Totals: e.sum,
		Files: shortPaths(e.wtf, e.files), Log: append([]logLine(nil), e.log...),
	}
	if !e.lastUpload.IsZero() {
		v.LastUpload = e.lastUpload.Unix()
	}
	if e.login != nil {
		v.Login = &loginView{Code: e.login.code, URL: e.login.url, ExpiresAt: e.login.expires.Unix(), Error: e.login.err}
	}
	return v
}

// shortPaths shows files relative to the WTF folder: "Account/NAME/SavedVariables/AZDAQ.lua".
func shortPaths(root string, files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		if rel, err := filepath.Rel(root, f); err == nil && !strings.HasPrefix(rel, "..") {
			f = rel
		}
		out = append(out, filepath.ToSlash(f))
	}
	return out
}

/* ---------- preview: exactly what would be uploaded ---------- */

type previewGroup struct {
	Market  string `json:"market"`
	Faction string `json:"faction"`
	Scans   int    `json:"scans"`
	Items   int    `json:"items"`
	From    int64  `json:"from"`
	To      int64  `json:"to"`
}

type previewView struct {
	Files  []string       `json:"files"`
	Groups []previewGroup `json:"groups"`
	Scans  int            `json:"scans"`
	// Sample is one real snapshot as it is sent, shortened to a few items.
	Sample   *model.Snapshot `json:"sample"`
	SampleOf int             `json:"sampleOf"` // how many items the full snapshot has
	Problems []string        `json:"problems"`
}

var factionNames = map[model.Faction]string{model.Alliance: "联盟", model.Horde: "部落", model.Neutral: "中立", model.Unknown: "阵营未知"}

// Preview parses the saved files now and summarises what an upload would send.
func (e *Engine) Preview() previewView {
	e.mu.Lock()
	cfg, wtf := e.cfg, e.wtf
	e.mu.Unlock()
	var v previewView
	if wtf == "" {
		if wtf = cfg.WTF; wtf == "" {
			wtf = gamedir.Find()
		}
	}
	if wtf == "" {
		v.Problems = append(v.Problems, "没有找到游戏的 WTF 文件夹。")
		return v
	}
	files, err := importer.FindFiles(wtf)
	if err != nil {
		v.Problems = append(v.Problems, err.Error())
		return v
	}
	v.Files = shortPaths(wtf, files)
	_, tz := time.Now().Zone()
	opt := importer.Options{Salt: cfg.Salt, TZOffset: int64(tz), Now: time.Now()}
	snaps := importer.ParseFiles(files, opt, func(file string, res importer.Result, err error) {
		if err != nil {
			v.Problems = append(v.Problems, filepath.Base(file)+"："+err.Error())
		}
	})
	v.Scans = len(snaps)
	groups := map[string]*previewGroup{}
	for _, s := range snaps {
		k := s.Market + "\x00" + string(s.Faction)
		g := groups[k]
		if g == nil {
			g = &previewGroup{Market: model.MarketLabel(s.Market), Faction: factionNames[s.Faction], From: s.Time, To: s.Time}
			groups[k] = g
		}
		g.Scans++
		g.Items += len(s.Items)
		g.From, g.To = min(g.From, s.Time), max(g.To, s.Time)
	}
	for _, g := range groups {
		v.Groups = append(v.Groups, *g)
	}
	sort.Slice(v.Groups, func(i, j int) bool { return v.Groups[i].To > v.Groups[j].To })
	if len(snaps) > 0 {
		latest := snaps[0]
		for _, s := range snaps {
			if s.Time > latest.Time {
				latest = s
			}
		}
		v.SampleOf = len(latest.Items)
		v.Sample = shorten(latest, 3)
	}
	return v
}

// shorten keeps n items (lowest item IDs, so the sample is stable) and their names.
func shorten(s model.Snapshot, n int) *model.Snapshot {
	ids := make([]string, 0, len(s.Items))
	for id := range s.Items {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if len(ids[i]) != len(ids[j]) {
			return len(ids[i]) < len(ids[j])
		}
		return ids[i] < ids[j]
	})
	if len(ids) > n {
		ids = ids[:n]
	}
	out := s
	out.Items, out.Meta = map[string]model.ItemObs{}, nil
	for _, id := range ids {
		out.Items[id] = s.Items[id]
		if m, ok := s.Meta[id]; ok {
			if out.Meta == nil {
				out.Meta = map[string]model.ItemMeta{}
			}
			m.Tooltip = nil // long; the window says tooltips are included
			out.Meta[id] = m
		}
	}
	return &out
}
