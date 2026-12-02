//go:build darwin

package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"fyne.io/systray"
)

//go:embed ui/icon-32.png
var trayIconData []byte

const launchAgent = "cn.azdaq.sync" // ~/Library/LaunchAgents/<this>.plist starts the program at login

// macShell is the menu bar icon plus the window. The window is the program's own page
// shown by Chrome (or Edge, Brave, Chromium) in "app" mode: a plain window with no address
// bar; without one of those it is a tab in the default browser. Closing the window leaves
// the program running in the menu bar.
type macShell struct {
	dir    string
	url    string
	cancel context.CancelFunc
}

func newShell(dir string, cancel context.CancelFunc) *macShell {
	return &macShell{dir: dir, cancel: cancel}
}

// OpenURL opens a web page or a folder with the default program.
func (s *macShell) OpenURL(u string) error {
	if os.Getenv("AZDAQ_NO_BROWSER") != "" { // tests
		fmt.Println("open:", u)
		return nil
	}
	return exec.Command("open", u).Start()
}

// appBrowser finds a browser that can show a page as an app window.
func appBrowser() string {
	home, _ := os.UserHomeDir()
	for _, base := range []string{"/Applications", filepath.Join(home, "Applications")} {
		for _, app := range []string{
			"Google Chrome.app/Contents/MacOS/Google Chrome",
			"Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"Brave Browser.app/Contents/MacOS/Brave Browser",
			"Chromium.app/Contents/MacOS/Chromium",
		} {
			if p := filepath.Join(base, app); isFile(p) {
				return p
			}
		}
	}
	return ""
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// ShowWindow opens the window. It uses its own browser profile folder, so the window does
// not mix with the user's browsing.
func (s *macShell) ShowWindow() {
	if s.url == "" {
		return
	}
	if os.Getenv("AZDAQ_NO_BROWSER") != "" { // tests
		fmt.Println("open:", s.url)
		return
	}
	if b := appBrowser(); b != "" {
		cmd := exec.Command(b, "--app="+s.url, "--user-data-dir="+filepath.Join(s.dir, "window"),
			fmt.Sprintf("--window-size=%d,%d", windowW, windowH),
			"--no-first-run", "--no-default-browser-check", "--disable-sync")
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
			return
		}
	}
	_ = s.OpenURL(s.url)
}

func (s *macShell) agentPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgent+".plist")
}

func (s *macShell) Autostart() *bool {
	on := s.agentPath() != "" && isFile(s.agentPath())
	return &on
}

// SetAutostart writes (or removes) a login item: a LaunchAgent that starts this program
// with -background when the user logs in.
func (s *macShell) SetAutostart(on bool) error {
	p := s.agentPath()
	if p == "" {
		return fmt.Errorf("找不到用户文件夹")
	}
	if !on {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>` + launchAgent + `</string>
  <key>ProgramArguments</key><array><string>` + xmlText(exe) + `</string><string>-background</string></array>
  <key>RunAtLoad</key><true/>
  <key>ProcessType</key><string>Interactive</string>
</dict></plist>
`
	return os.WriteFile(p, []byte(plist), 0o644)
}

func xmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func (s *macShell) Quit() { systray.Quit() }

// CanSelfUpdate: the Mac build is not published on the website; it is rebuilt from source.
func (s *macShell) CanSelfUpdate() bool { return false }
func (s *macShell) Restart() error      { return nil }

// Run shows the menu bar icon and blocks until 退出 is chosen.
func (s *macShell) Run(ctx context.Context, e *Engine, url string, show bool) {
	s.url = url
	runTray(ctx, e, s, show, func() { systray.SetIcon(trayIconData) }, func() { s.cancel() })
}

func (s *macShell) CanPick() bool { return true }

// PickGameFile asks for the game with the system's file dialog: the player picks
// "World of Warcraft.app" (or the game folder). It returns the folder that holds what was
// picked, "" when the dialog is cancelled.
func (s *macShell) PickGameFile() (string, error) {
	script := `POSIX path of (choose file with prompt "选择游戏安装文件夹里的“魔兽世界”程序（World of Warcraft）" default location (POSIX file "/Applications"))`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return "", nil // cancelled (osascript exits with an error then)
	}
	p := strings.TrimRight(strings.TrimSpace(string(out)), "/")
	if strings.HasSuffix(p, ".app") { // an app is a folder: the game folder is the one around it
		p = filepath.Dir(p)
	}
	return p, nil
}

// showFatal tells the user why the program could not start (there is no console).
func showFatal(msg string) {
	script := `display alert "艾斯达克同步" message ` + appleString(msg) + ` as critical`
	_ = exec.Command("osascript", "-e", script).Run()
}

func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
