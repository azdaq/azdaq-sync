package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeShell struct{ opened []string }

func (f *fakeShell) OpenURL(u string) error        { f.opened = append(f.opened, u); return nil }
func (f *fakeShell) ShowWindow()                   {}
func (f *fakeShell) Autostart() *bool              { return nil }
func (f *fakeShell) SetAutostart(bool) error       { return nil }
func (f *fakeShell) Quit()                         {}
func (f *fakeShell) PickGameFile() (string, error) { return "", nil }
func (f *fakeShell) CanPick() bool                 { return false }

func TestConfigFirstRunAndReload(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AZDAQ_SERVER", "")
	c, err := loadConfig(dir)
	if err != nil || len(c.Salt) != 32 || c.Server != defaultServer {
		t.Fatalf("first run: %+v %v", c, err)
	}
	c.Token, c.Username = "tok", "金掌柜"
	if err := saveConfig(dir, c); err != nil {
		t.Fatal(err)
	}
	again, err := loadConfig(dir)
	if err != nil || again != c {
		t.Fatalf("reload: %+v %v", again, err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "config.json")); info.Mode().Perm()&0o077 != 0 && !strings.Contains(os.Getenv("OS"), "Windows") {
		t.Errorf("config readable by others: %v", info.Mode())
	}
	// A damaged file must not lock the user out.
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{broken"), 0o600)
	if c, err := loadConfig(dir); err != nil || c.Salt == "" || c.Token != "" {
		t.Errorf("damaged config: %+v %v", c, err)
	}
}

// Only the window itself may use the local API.
func TestWindowAPIIsPrivate(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := loadConfig(dir)
	sh := &fakeShell{}
	ui, err := startWebUI(newEngine(dir, cfg, sh.OpenURL), sh)
	if err != nil {
		t.Fatal(err)
	}
	defer ui.srv.Shutdown(context.Background())
	base := "http://" + ui.host

	get := func(c *http.Client, url string, hdr ...string) int {
		req, _ := http.NewRequest("GET", url, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			if hdr[i] == "Host" {
				req.Host = hdr[i+1]
			} else {
				req.Header.Set(hdr[i], hdr[i+1])
			}
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	post := func(c *http.Client, path string, hdr ...string) int {
		req, _ := http.NewRequest("POST", base+path, strings.NewReader("{}"))
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	stranger := &http.Client{}
	if got := get(stranger, base+"/api/state"); got != 403 {
		t.Errorf("state without the key: %d", got)
	}
	if got := get(stranger, base+"/?k=wrong"); got != 403 {
		t.Errorf("page with a wrong key: %d", got)
	}
	if got := get(stranger, base+"/", "Host", "evil.example"); got != 403 {
		t.Errorf("page under another host name (DNS rebinding): %d", got)
	}

	jar, _ := cookiejar.New(nil)
	window := &http.Client{Jar: jar}
	if got := get(window, ui.URL()); got != 200 {
		t.Fatalf("opening the window: %d", got)
	}
	if got := get(window, base+"/api/state"); got != 200 {
		t.Errorf("state from the window: %d", got)
	}
	if got := post(window, "/api/sync"); got != 403 {
		t.Errorf("change without the window's header: %d", got)
	}
	if got := post(window, "/api/sync", "X-AZDAQ-UI", "1", "Origin", "https://evil.example"); got != 403 {
		t.Errorf("change from another site: %d", got)
	}
	if got := post(window, "/api/sync", "X-AZDAQ-UI", "1", "Origin", base); got != 204 {
		t.Errorf("change from the window: %d", got)
	}
}

func TestResolveWTF(t *testing.T) {
	root := t.TempDir()
	wtf := filepath.Join(root, "_forever_", "WTF")
	os.MkdirAll(wtf, 0o755)
	exe := filepath.Join(root, "_forever_", "Wow.exe")
	os.WriteFile(exe, nil, 0o644)
	acct := filepath.Join(wtf, "Account", "ME")
	os.MkdirAll(acct, 0o755)
	stray := filepath.Join(t.TempDir(), "notes.txt")
	os.WriteFile(stray, nil, 0o644)
	if _, err := resolveWTF(stray); err == nil {
		t.Error("a file outside the game must be refused")
	}
	for in, want := range map[string]string{"": "", root: wtf, `"` + root + `"`: wtf, wtf: wtf, exe: wtf, acct: acct} {
		if got, err := resolveWTF(in); err != nil || got != want {
			t.Errorf("resolveWTF(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := resolveWTF(filepath.Join(root, "missing")); err == nil {
		t.Error("a missing folder must be refused")
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func TestInstallAddon(t *testing.T) {
	game := t.TempDir()
	wtf := filepath.Join(game, "_forever_", "WTF")
	os.MkdirAll(wtf, 0o755)
	addons := addonsDir(wtf)
	if addons != filepath.Join(game, "_forever_", "Interface", "AddOns") || addonsDir(filepath.Join(wtf, "Account", "ME")) != "" {
		t.Fatalf("addonsDir = %q", addons)
	}
	if got := installedAddon(addons); got != "" {
		t.Fatalf("nothing installed yet, got %q", got)
	}

	good := zipOf(t, map[string]string{"AZDAQ/AZDAQ.toc": "## Interface: 11508\n## Version: 0.4.2\nCore.lua\n", "AZDAQ/Core.lua": "-- code"})
	sum := sha256.Sum256(good)
	info := addonInfo{Version: "0.4.2", URL: "/download/AZDAQ-0.4.2.zip", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(good))}
	served := good
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/addon":
			json.NewEncoder(w).Encode(info)
		case info.URL:
			w.Write(served)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg, _ := loadConfig(dir)
	cfg.Server, cfg.WTF = srv.URL, wtf
	e := newEngine(dir, cfg, nil)

	if v, err := e.InstallAddon(context.Background()); err != nil || v != "0.4.2" {
		t.Fatalf("install: %q %v", v, err)
	}
	if st := e.addonState(); st.Installed != "0.4.2" || st.Latest != "0.4.2" || st.Folder != addons {
		t.Errorf("state after install: %+v", st)
	}

	// An update replaces the folder as a whole: files of the old version do not linger.
	os.WriteFile(filepath.Join(addons, "AZDAQ", "Old.lua"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(addons, "AZDAQ", "AZDAQ.toc"), []byte("## Version: 0.4.1\n"), 0o644)
	if v, err := e.InstallAddon(context.Background()); err != nil || v != "0.4.2" {
		t.Fatalf("update: %q %v", v, err)
	}
	if exists(filepath.Join(addons, "AZDAQ", "Old.lua")) {
		t.Error("the old version's file is still there")
	}
	if left, _ := filepath.Glob(filepath.Join(addons, "AZDAQ.azdaq-*")); len(left) != 0 {
		t.Errorf("temporary folders left behind: %v", left)
	}

	// A download that does not match the published checksum is refused, the addon untouched.
	served = zipOf(t, map[string]string{"AZDAQ/AZDAQ.toc": "## Version: 6.6.6\n"})
	if _, err := e.InstallAddon(context.Background()); err == nil {
		t.Error("a tampered download must be refused")
	}
	if got := installedAddon(addons); got != "0.4.2" {
		t.Errorf("addon after a refused download: %q", got)
	}
}

// Archives that try to write outside the addon folder are refused entirely.
func TestInstallAddonRefusesBadArchives(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"parent path":   {"AZDAQ/AZDAQ.toc": "## Version: 1\n", "AZDAQ/../../evil.lua": "x"},
		"other folder":  {"AZDAQ/AZDAQ.toc": "## Version: 1\n", "Other/x.lua": "x"},
		"top level":     {"AZDAQ/AZDAQ.toc": "## Version: 1\n", "evil.exe": "x"},
		"backslash":     {"AZDAQ/AZDAQ.toc": "## Version: 1\n", `AZDAQ/..\..\evil.lua`: "x"},
		"drive letter":  {"AZDAQ/AZDAQ.toc": "## Version: 1\n", "AZDAQ/C:/evil.lua": "x"},
		"no toc at all": {"AZDAQ/Core.lua": "x"},
	} {
		addons := filepath.Join(t.TempDir(), "AddOns")
		os.MkdirAll(filepath.Join(addons, "AZDAQ"), 0o755)
		os.WriteFile(filepath.Join(addons, "AZDAQ", "AZDAQ.toc"), []byte("## Version: 0.4.2\n"), 0o644)
		if err := installAddonZip(zipOf(t, files), addons); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if got := installedAddon(addons); got != "0.4.2" {
			t.Errorf("%s: the installed addon changed to %q", name, got)
		}
		if entries, _ := os.ReadDir(filepath.Dir(addons)); len(entries) != 1 {
			t.Errorf("%s: something was written outside AddOns: %v", name, entries)
		}
		if left, _ := filepath.Glob(filepath.Join(addons, "AZDAQ.azdaq-*")); len(left) != 0 {
			t.Errorf("%s: temporary folders left behind", name)
		}
	}
}
