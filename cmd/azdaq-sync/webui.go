package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/azdaq/azdaq-sync/gamedir"
)

// The window is a small web page served from this program to this computer only
// (127.0.0.1, a random port). A random key, handed to the window when it opens, is
// required for every request, so other programs and web pages cannot drive it.

//go:embed ui
var uiFiles embed.FS

const uiCookie = "azdaq_ui"

// shell is what the window needs from the operating system (see shell_*.go).
type shell interface {
	OpenURL(url string) error
	ShowWindow()
	Autostart() *bool // nil = not supported here
	SetAutostart(on bool) error
	Quit()
	// PickGameFile shows a file dialog for Wow.exe: "" = cancelled. CanPick says whether
	// this system has one.
	PickGameFile() (string, error)
	CanPick() bool
	// CanSelfUpdate says whether the program can replace itself here; Restart starts the
	// (new) program file and ends this one.
	CanSelfUpdate() bool
	Restart() error
}

type webUI struct {
	e    *Engine
	sh   shell
	key  string
	dir  string // config folder (instance.json lives there)
	host string // "127.0.0.1:<port>"
	srv  *http.Server
}

func startWebUI(e *Engine, sh shell) (*webUI, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	u := &webUI{e: e, sh: sh, key: hex.EncodeToString(raw), host: ln.Addr().String()}
	static, _ := fs.Sub(uiFiles, "ui")
	mux := http.NewServeMux()
	mux.Handle("GET /", u.page(http.FileServerFS(static)))
	mux.HandleFunc("GET /api/ping", u.ping)
	mux.HandleFunc("POST /api/show", u.show)
	mux.HandleFunc("GET /api/state", u.auth(u.state))
	mux.HandleFunc("GET /api/preview", u.auth(u.preview))
	mux.HandleFunc("POST /api/terms", u.auth(u.acceptTerms))
	mux.HandleFunc("POST /api/login", u.auth(u.login))
	mux.HandleFunc("POST /api/login/cancel", u.auth(u.loginCancel))
	mux.HandleFunc("POST /api/logout", u.auth(u.logout))
	mux.HandleFunc("POST /api/sync", u.auth(u.syncNow))
	mux.HandleFunc("POST /api/settings", u.auth(u.settings))
	mux.HandleFunc("POST /api/pick", u.auth(u.pick))
	mux.HandleFunc("POST /api/addon/install", u.auth(u.installAddon))
	mux.HandleFunc("POST /api/update", u.auth(u.selfUpdate))
	mux.HandleFunc("POST /api/open", u.auth(u.open))
	mux.HandleFunc("POST /api/quit", u.auth(u.quit))
	u.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = u.srv.Serve(ln) }()
	return u, nil
}

// URL opens the window: the key in it is exchanged for a cookie on first load.
func (u *webUI) URL() string { return "http://" + u.host + "/?k=" + u.key }

func (u *webUI) keyOK(k string) bool {
	return subtle.ConstantTimeCompare([]byte(k), []byte(u.key)) == 1
}

// page serves the window's files. "/?k=<key>" stores the key in a cookie and reloads
// without it, so the key does not stay in the address or the history.
func (u *webUI) page(files http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host != u.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if k := r.URL.Query().Get("k"); k != "" && r.URL.Path == "/" {
			if !u.keyOK(k) {
				http.Error(w, "请从"+trayIcon+"重新打开艾斯达克同步。", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: uiCookie, Value: u.key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	}
}

// auth lets a request through only from the window itself: right host (stops DNS
// rebinding), right cookie, and for changes the page's own origin plus a custom header
// (which a cross-site form or script cannot send without permission).
func (u *webUI) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(uiCookie)
		if r.Host != u.host || err != nil || !u.keyOK(c.Value) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "请从" + trayIcon + "重新打开艾斯达克同步。"})
			return
		}
		if r.Method != http.MethodGet {
			if o := r.Header.Get("Origin"); (o != "" && o != "http://"+u.host) || r.Header.Get("X-AZDAQ-UI") != "1" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
				return
			}
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return false
	}
	return true
}

// ping and show are for a second copy of the program: it finds the running one through
// instance.json, asks it to show its window, and exits. The key comes from that file,
// which only this user can read.
func (u *webUI) ping(w http.ResponseWriter, r *http.Request) {
	if r.Host != u.host || !u.keyOK(r.URL.Query().Get("k")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	fmt.Fprint(w, "azdaq-sync")
}

func (u *webUI) show(w http.ResponseWriter, r *http.Request) {
	if r.Host != u.host || !u.keyOK(r.URL.Query().Get("k")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	u.sh.ShowWindow()
	w.WriteHeader(http.StatusNoContent)
}

func (u *webUI) state(w http.ResponseWriter, r *http.Request) {
	v := u.e.State()
	v.Autostart = u.sh.Autostart()
	v.CanPick = u.sh.CanPick()
	v.GameApp, v.Tray = gameApp, trayName
	v.Addon = u.e.addonState()
	v.Prices = u.e.pricesState()
	v.Update = u.e.updateState(u.sh.CanSelfUpdate())
	writeJSON(w, http.StatusOK, v)
}

func (u *webUI) preview(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, u.e.Preview())
}

func (u *webUI) login(w http.ResponseWriter, r *http.Request) {
	if err := u.e.StartLogin(); err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	u.state(w, r)
}

func (u *webUI) acceptTerms(w http.ResponseWriter, r *http.Request) {
	if err := u.e.AcceptTerms(); err != nil {
		fail(w, http.StatusInternalServerError, "保存设置失败："+err.Error())
		return
	}
	u.state(w, r)
}

func (u *webUI) loginCancel(w http.ResponseWriter, r *http.Request) {
	u.e.CancelLogin()
	u.state(w, r)
}

func (u *webUI) logout(w http.ResponseWriter, r *http.Request) {
	if err := u.e.Logout(); err != nil {
		fail(w, http.StatusInternalServerError, "保存设置失败："+err.Error())
		return
	}
	u.state(w, r)
}

func (u *webUI) syncNow(w http.ResponseWriter, r *http.Request) {
	u.e.kick() // a fresh watch reads every file again; scans already sent are skipped
	w.WriteHeader(http.StatusNoContent)
}

// resolveWTF accepts the game program (Wow.exe), the game folder or the WTF folder, and
// returns the folder to watch. An account or SavedVariables folder is taken as it is.
func resolveWTF(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), `"`)
	if p == "" {
		return "", nil
	}
	if d := gamedir.FromPath(p); d != "" {
		return d, nil
	}
	if gamedir.IsDir(p) && (filepath.Base(p) == "SavedVariables" || filepath.Base(filepath.Dir(p)) == "Account") {
		return p, nil
	}
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("这个位置不存在：" + p)
	}
	return "", errors.New("这里没有找到游戏的 WTF 文件夹。请选游戏安装文件夹里的 " + gameApp + "。")
}

// POST /api/pick: the system's file dialog, to point at Wow.exe.
func (u *webUI) pick(w http.ResponseWriter, r *http.Request) {
	p, err := u.sh.PickGameFile()
	if err != nil {
		fail(w, http.StatusInternalServerError, "打不开选择窗口："+err.Error())
		return
	}
	if p == "" { // cancelled
		u.state(w, r)
		return
	}
	wtf, err := resolveWTF(p)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := u.e.update(func(c *Config) { c.WTF = wtf }); err != nil {
		fail(w, http.StatusInternalServerError, "保存设置失败："+err.Error())
		return
	}
	u.state(w, r)
}

func (u *webUI) settings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		WTF       *string `json:"wtf"`
		Paused    *bool   `json:"paused"`
		Autostart *bool   `json:"autostart"`
		Prices    *bool   `json:"prices"`
	}
	if !readBody(w, r, &in) {
		return
	}
	var wtf string
	if in.WTF != nil {
		var err error
		if wtf, err = resolveWTF(*in.WTF); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Autostart != nil {
		if err := u.sh.SetAutostart(*in.Autostart); err != nil {
			fail(w, http.StatusInternalServerError, "设置开机启动失败："+err.Error())
			return
		}
	}
	if in.WTF != nil || in.Paused != nil || in.Prices != nil {
		err := u.e.update(func(c *Config) {
			if in.Prices != nil {
				c.NoPrices = !*in.Prices
			}
			if in.WTF != nil {
				c.WTF = wtf
			}
			if in.Paused != nil {
				c.Paused = *in.Paused
			}
		})
		if err != nil {
			fail(w, http.StatusInternalServerError, "保存设置失败："+err.Error())
			return
		}
	}
	u.state(w, r)
}

// POST /api/addon/install: download the current addon and put it into the game's AddOns.
func (u *webUI) installAddon(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if _, err := u.e.InstallAddon(ctx); err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	// Installing replaces the whole addon folder, the price history with it: write it again.
	if _, err := u.e.refreshPrices(ctx); err != nil {
		u.e.logf("warn", "游戏内价格数据没有更新：%v。稍后自动重试。", err)
	}
	u.state(w, r)
}

// POST /api/update: download the newest build, check its signature, replace the program
// file and restart.
func (u *webUI) selfUpdate(w http.ResponseWriter, r *http.Request) {
	if !u.sh.CanSelfUpdate() {
		fail(w, http.StatusBadRequest, "这个系统上不能自动更新，请到艾斯达克网站重新下载。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	info, data, err := u.e.DownloadUpdate(ctx)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	exe, err := os.Executable()
	if err == nil {
		err = replaceProgram(exe, data)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	u.e.logf("ok", "已更新到 %s，正在重启。", info.Version)
	writeJSON(w, http.StatusOK, map[string]string{"version": info.Version})
	go func() {
		time.Sleep(400 * time.Millisecond) // let the answer reach the window
		// The new program must not mistake this one for a running copy.
		_ = os.Remove(filepath.Join(u.dir, "instance.json"))
		_ = u.sh.Restart()
	}()
}

// open shows a page or folder with the system's default program. Only a fixed list of
// targets: the window cannot make this program open arbitrary addresses.
func (u *webUI) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target string `json:"target"`
	}
	if !readBody(w, r, &in) {
		return
	}
	st := u.e.State()
	server := strings.TrimRight(st.Server, "/")
	var target string
	switch in.Target {
	case "site":
		target = server + "/"
	case "contribute":
		target = server + "/#contribute"
	case "privacy":
		target = server + "/#privacy"
	case "source":
		target = sourceURL
	case "login":
		if st.Login != nil {
			target = st.Login.URL
		}
	case "folder":
		target = st.WTF
	case "addons":
		target = u.e.addonState().Folder
	}
	if target == "" {
		fail(w, http.StatusBadRequest, "没有可以打开的内容")
		return
	}
	if err := u.sh.OpenURL(target); err != nil {
		fail(w, http.StatusInternalServerError, "打不开："+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (u *webUI) quit(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
	go func() { time.Sleep(200 * time.Millisecond); u.sh.Quit() }()
}

/* ---------- one running copy ---------- */

type instanceFile struct {
	Host string `json:"host"`
	Key  string `json:"key"`
	PID  int    `json:"pid"`
}

// wakeRunningInstance asks an already running copy to show its window. It reports whether
// one answered.
func wakeRunningInstance(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "instance.json"))
	if err != nil {
		return false
	}
	var in instanceFile
	if json.Unmarshal(b, &in) != nil || !strings.HasPrefix(in.Host, "127.0.0.1:") {
		return false
	}
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://" + in.Host + "/api/ping?k=" + in.Key)
	if err != nil {
		return false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	if resp, err := c.Post("http://"+in.Host+"/api/show?k="+in.Key, "text/plain", nil); err == nil {
		resp.Body.Close()
	}
	return true
}

func (u *webUI) writeInstance(dir string) error {
	u.dir = dir
	b, _ := json.Marshal(instanceFile{Host: u.host, Key: u.key, PID: os.Getpid()})
	return os.WriteFile(filepath.Join(dir, "instance.json"), b, 0o600)
}
