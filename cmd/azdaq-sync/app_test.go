package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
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
	"time"

	"github.com/azdaq/azdaq-sync/release"
	"github.com/azdaq/azdaq-sync/savedvars"
)

type fakeShell struct{ opened []string }

func (f *fakeShell) OpenURL(u string) error        { f.opened = append(f.opened, u); return nil }
func (f *fakeShell) ShowWindow()                   {}
func (f *fakeShell) Autostart() *bool              { return nil }
func (f *fakeShell) SetAutostart(bool) error       { return nil }
func (f *fakeShell) Quit()                         {}
func (f *fakeShell) PickGameFile() (string, error) { return "", nil }
func (f *fakeShell) CanSelfUpdate() bool           { return false }
func (f *fakeShell) Restart() error                { return nil }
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

func TestSelfUpdateDownload(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, otherKey, _ := ed25519.GenerateKey(nil)
	testReleaseKey = pub
	defer func() { testReleaseKey = nil }()

	var info release.Info
	var served []byte
	offer := func(version string, file []byte, signer ed25519.PrivateKey) {
		sum := sha256.Sum256(file)
		info = release.Info{Version: version, URL: "/download/azdaq-sync-" + version + ".exe", SHA256: hex.EncodeToString(sum[:]),
			Size: int64(len(file)), Sig: release.Sign(signer, version, file)}
		served = file
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/sync-app" && info.Version == "":
			http.NotFound(w, r)
		case r.URL.Path == "/api/sync-app":
			json.NewEncoder(w).Encode(info)
		case r.URL.Path == info.URL:
			w.Write(served)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfg, _ := loadConfig(dir)
	cfg.Server = srv.URL
	e := newEngine(dir, cfg, nil)
	ctx := context.Background()

	// The site offers no build yet: nothing to do, and no update is announced.
	if _, _, err := e.DownloadUpdate(ctx); err == nil {
		t.Error("no build offered: there is nothing to install")
	}
	if st := e.updateState(true); st.Available || st.Latest != "" {
		t.Errorf("state with no build: %+v", st)
	}

	next := []byte("the next version of the program")
	offer("99.0.0", next, key)
	got, data, err := e.DownloadUpdate(ctx)
	if err != nil || got.Version != "99.0.0" || string(data) != string(next) {
		t.Fatalf("a signed newer build: %v", err)
	}
	if st := e.updateState(true); !st.Available || st.Latest != "99.0.0" {
		t.Errorf("state with a newer build: %+v", st)
	}
	if st := e.updateState(false); st.Available {
		t.Error("no update is announced where the program cannot update itself")
	}

	offer(appVersion, next, key)
	if _, _, err := e.DownloadUpdate(ctx); err == nil {
		t.Error("the same version is not an update")
	}
	offer("0.0.1", next, key)
	if _, _, err := e.DownloadUpdate(ctx); err == nil {
		t.Error("an older version must be refused (no downgrade)")
	}
	offer("99.0.0", next, otherKey)
	if _, _, err := e.DownloadUpdate(ctx); err == nil {
		t.Error("a build signed by someone else must be refused")
	}
	offer("99.0.0", next, key)
	served = []byte("something else entirely")
	if _, _, err := e.DownloadUpdate(ctx); err == nil {
		t.Error("a swapped download must be refused")
	}
	// A valid old build offered under a newer version number.
	offer("0.0.1", next, key)
	info.Version = "99.0.0"
	if _, _, err := e.DownloadUpdate(ctx); err == nil {
		t.Error("a relabelled old build must be refused")
	}
}

func TestReplaceProgram(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "azdaq-sync.exe")
	os.WriteFile(exe, []byte("old"), 0o755)
	if err := replaceProgram(exe, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new" {
		t.Errorf("program after update: %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "old" {
		t.Errorf("the previous version is kept until the next start: %q", b)
	}
	// A second update cleans up the first one's leftovers.
	if err := replaceProgram(exe, []byte("newer")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "new" {
		t.Errorf("leftover after a second update: %q", b)
	}
	// The program file is missing (cannot be moved aside): nothing half-written stays.
	gone := filepath.Join(dir, "missing.exe")
	if err := replaceProgram(gone, []byte("x")); err == nil {
		t.Error("replacing a missing program must fail")
	}
	if exists(gone) || exists(gone+".new") {
		t.Error("a failed update left files behind")
	}
}

// With AZDAQ_E2E_SERVER set to a site that offers a newer, properly signed build, this
// checks the whole download against the real built-in release key:
//
//	AZDAQ_E2E_SERVER=http://127.0.0.1:18081 go test ./cmd/azdaq-sync -run TestSelfUpdateAgainstSite -v
func TestSelfUpdateAgainstSite(t *testing.T) {
	server := os.Getenv("AZDAQ_E2E_SERVER")
	if server == "" {
		t.Skip("set AZDAQ_E2E_SERVER to run")
	}
	dir := t.TempDir()
	cfg, _ := loadConfig(dir)
	cfg.Server = server
	e := newEngine(dir, cfg, nil)
	info, data, err := e.DownloadUpdate(context.Background())
	if err != nil {
		t.Fatalf("update from %s: %v", server, err)
	}
	t.Logf("verified build %s, %d bytes, signed with the built-in release key", info.Version, len(data))
}

func TestTermsBeforeSignIn(t *testing.T) {
	dir := t.TempDir()
	cfg, err := loadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server = "http://127.0.0.1:1" // never reached: sign-in is refused first
	e := newEngine(dir, cfg, nil)
	if st := e.State(); st.TermsOK {
		t.Fatal("a fresh install has not agreed yet")
	}
	if err := e.StartLogin(); err == nil || !strings.Contains(err.Error(), "数据共享说明") {
		t.Fatalf("sign-in before agreeing: %v", err)
	}

	// An old install that is already signed in stops uploading until the player agrees.
	cfg.Token = "tok"
	e = newEngine(dir, cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go e.Run(ctx)
	waitFor(t, func() bool { return e.State().Status == statusNeedTerms })

	if err := e.AcceptTerms(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return e.State().Status != statusNeedTerms })
	cancel()
	if again, _ := loadConfig(dir); again.Terms != termsVersion {
		t.Errorf("agreement not saved: %d", again.Terms)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// The website's price history is written into the addon's Data.lua: only for the markets
// the player is in, only well-formed lines, and only into an addon that has the file.
func TestPricesIntoAddon(t *testing.T) {
	game := t.TempDir()
	wtf := filepath.Join(game, "_forever_", "WTF")
	saved := filepath.Join(wtf, "Account", "ME", "SavedVariables")
	addon := filepath.Join(addonsDir(wtf), addonName)
	os.MkdirAll(saved, 0o755)
	os.MkdirAll(addon, 0o755)
	os.WriteFile(filepath.Join(addon, "AZDAQ.toc"), []byte("## Version: 0.5.0\nCore.lua\nData.lua\n"), 0o644)
	azdaqLua := filepath.Join(saved, "AZDAQ.lua")
	os.WriteFile(azdaqLua, []byte(`
AZDAQ_DB = {
	["format"] = 1,
	["me"] = { ["mk"] = "forever:5:100", ["fx"] = "H" },
	["snapshots"] = {
		{ ["mk"] = "forever:5:100", ["fx"] = "H", ["t"] = 1, ["items"] = {} },
		{ ["mk"] = "forever:5:000", ["fx"] = "A", ["t"] = 2, ["items"] = {} },
	},
}
`), 0o644)
	other := filepath.Join(saved, "Auctionator.lua")
	os.WriteFile(other, []byte(`AUCTIONATOR_PRICE_DATABASE = { ["mk"] = "not-a-market" }`), 0o644)

	if got := playedMarkets([]string{other, azdaqLua}); len(got) != 2 || got[0] != "forever:5:100" || got[1] != "forever:5:000" {
		t.Fatalf("playedMarkets = %q", got)
	}

	var asked []string
	answer := map[string]string{
		"forever:5:100|H": `{"v":1,"t":1796112000,"days":7,"market":"forever:5:100","faction":"H","items":{
			"14047":"2500,2600,400,2000|1800,,2000,2100,2200,2400,2600",
			"13468":",,,|900000,,,,,,",
			"7":"1,1,1,1|1,1,1,1,1,1,1\"} os.exit() --",
			"8":"1,1,1,1|1,1,1,1,1,1",
			"-5":"1,1,1,1|1,1,1,1,1,1,1",
			"x]=1,[9":"1,1,1,1|1,1,1,1,1,1,1"}}`,
		"forever:5:100|N": `{"v":1,"t":1796112000,"days":7,"items":{}}`,
		"forever:5:000|A": `{"v":1,"t":1796112001,"days":7,"items":{"7078":"100,100,5,100|100,100,100,100,100,100,100"}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/addon-data" {
			http.NotFound(w, r)
			return
		}
		key := r.URL.Query().Get("market") + "|" + r.URL.Query().Get("faction")
		asked = append(asked, key)
		if a, ok := answer[key]; ok {
			w.Write([]byte(a))
			return
		}
		w.Write([]byte(`{"v":1,"t":1796112000,"days":7,"items":{}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg, _ := loadConfig(dir)
	cfg.Server, cfg.WTF, cfg.Terms = srv.URL, wtf, termsVersion
	e := newEngine(dir, cfg, nil)
	e.files = []string{other, azdaqLua}
	ctx := context.Background()

	// An addon from before 0.5.0 has no Data.lua: nothing is asked, nothing is written.
	if n, err := e.refreshPrices(ctx); n != 0 || err != nil || len(asked) != 0 {
		t.Fatalf("old addon: n=%d err=%v asked=%v", n, err, asked)
	}
	if v := e.pricesState(); !v.On || v.Ready {
		t.Errorf("state with an old addon = %+v", v)
	}
	target := filepath.Join(addon, dataFile)
	os.WriteFile(target, []byte("-- empty\n"), 0o644)

	n, err := e.refreshPrices(ctx)
	if err != nil || n != 3 {
		t.Fatalf("refreshPrices = %d, %v", n, err)
	}
	if len(asked) != 6 {
		t.Errorf("want 2 markets x 3 factions asked, got %v", asked)
	}
	got, _ := os.ReadFile(target)
	want := `-- Price history from the AZDAQ website, written by azdaq-sync. Do not edit:
-- it is replaced regularly. See Market.lua for the format.
AZDAQ_DATA = { v = 1, markets = {
["forever:5:000"] = {
A = { t = 1796112001, n = 1, items = {
[7078]="100,100,5,100|100,100,100,100,100,100,100",
} },
},
["forever:5:100"] = {
H = { t = 1796112000, n = 2, items = {
[13468]=",,,|900000,,,,,,",
[14047]="2500,2600,400,2000|1800,,2000,2100,2200,2400,2600",
} },
},
} }
`
	if string(got) != want {
		t.Errorf("Data.lua:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Stat(target + ".azdaq-new"); err == nil {
		t.Error("the temporary file was left behind")
	}
	// What we wrote is valid Lua data: the SavedVariables parser reads it back.
	vars, err := savedvars.ParseFile(got[bytes.Index(got, []byte("AZDAQ_DATA")):])
	if err != nil {
		t.Fatalf("Data.lua does not parse: %v", err)
	}
	h := vars["AZDAQ_DATA"].(savedvars.Table).Sub("markets").Sub("forever:5:100").Sub("H")
	if h == nil || h.Sub("items").Get(14047) != "2500,2600,400,2000|1800,,2000,2100,2200,2400,2600" {
		t.Errorf("parsed back: %v", h)
	}
	if v := e.pricesState(); !v.Ready || v.Items != 3 || v.Markets != 2 || v.At == 0 {
		t.Errorf("state after writing = %+v", v)
	}

	// Switched off, or before agreeing to the terms: nothing is asked.
	asked = nil
	e.cfg.NoPrices = true
	if n, _ := e.refreshPrices(ctx); n != 0 || len(asked) != 0 || e.pricesState().On {
		t.Errorf("switched off: n=%d asked=%v", n, asked)
	}
	e.cfg.NoPrices, e.cfg.Terms = false, 0
	if n, _ := e.refreshPrices(ctx); n != 0 || len(asked) != 0 {
		t.Errorf("terms not accepted: n=%d asked=%v", n, asked)
	}
	e.cfg.Terms = termsVersion

	// A server that answers nonsense leaves the file as it was.
	answer["forever:5:100|H"] = `{"v":2,"items":{}}`
	if _, err := e.refreshPrices(ctx); err == nil {
		t.Error("an unknown format must be an error")
	}
	if now, _ := os.ReadFile(target); string(now) != want {
		t.Error("Data.lua changed although the download failed")
	}
}
