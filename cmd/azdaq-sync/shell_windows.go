//go:build windows

package main

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed ui/icon.ico
var trayIcon []byte

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "AZDAQSync"
)

// winShell is the Windows tray icon plus the window, which is the program's own page
// shown by Microsoft Edge (part of Windows 10 and 11) in "app" mode: a plain window with
// no address bar. Closing the window leaves the program running in the tray.
type winShell struct {
	dir    string
	url    string
	cancel context.CancelFunc
}

func newShell(dir string, cancel context.CancelFunc) *winShell {
	return &winShell{dir: dir, cancel: cancel}
}

// OpenURL opens a web page or a folder with the default program.
func (s *winShell) OpenURL(u string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}

// appBrowser finds a browser that can show a page as an app window.
func appBrowser() string {
	var candidates []string
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
		if base == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"))
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// ShowWindow opens the window. It uses its own browser profile folder, so the window
// does not mix with the user's browsing and remembers its own size.
func (s *winShell) ShowWindow() {
	if s.url == "" {
		return
	}
	if b := appBrowser(); b != "" {
		cmd := exec.Command(b, "--app="+s.url, "--user-data-dir="+filepath.Join(s.dir, "window"),
			"--window-size=460,780", "--no-first-run", "--no-default-browser-check", "--disable-sync")
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
			return
		}
	}
	_ = s.OpenURL(s.url) // no Edge or Chrome: a normal browser tab still works
}

func (s *winShell) Autostart() *bool {
	on := false
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetStringValue(runValue); err == nil && v != "" {
			on = true
		}
		k.Close()
	}
	return &on
}

func (s *winShell) SetAutostart(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runValue); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runValue, `"`+exe+`" -background`)
}

func (s *winShell) Quit() { systray.Quit() }

var statusText = map[string]string{
	statusNeedLogin: "还没有登录",
	statusNoGame:    "没有找到游戏文件夹",
	statusPaused:    "已暂停",
	statusWatching:  "正在等待游戏保存数据",
	statusUploading: "正在上传",
	statusRetrying:  "上传失败，稍后重试",
}

// Run shows the tray icon and blocks until 退出 is chosen.
func (s *winShell) Run(ctx context.Context, e *Engine, url string, show bool) {
	s.url = url
	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTitle(appName)
		systray.SetTooltip(appName)
		systray.SetOnTapped(s.ShowWindow) // left click on the icon
		mStatus := systray.AddMenuItem(appName, "")
		mStatus.Disable()
		systray.AddSeparator()
		mOpen := systray.AddMenuItem("打开窗口", "")
		mSync := systray.AddMenuItem("立即同步", "")
		mPause := systray.AddMenuItem("暂停同步", "")
		mSite := systray.AddMenuItem("打开艾斯达克网站", "")
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("退出", "")
		if show {
			s.ShowWindow()
		}
		go func() {
			tick := time.NewTicker(2 * time.Second)
			defer tick.Stop()
			last := ""
			for {
				st := e.State()
				if line := statusText[st.Status]; line != last {
					last = line
					mStatus.SetTitle(line)
					systray.SetTooltip(appName + "：" + line)
				}
				if st.Paused {
					mPause.SetTitle("继续同步")
				} else {
					mPause.SetTitle("暂停同步")
				}
				select {
				case <-ctx.Done():
					systray.Quit()
					return
				case <-tick.C:
				case <-mOpen.ClickedCh:
					s.ShowWindow()
				case <-mSync.ClickedCh:
					e.kick()
				case <-mPause.ClickedCh:
					paused := !e.config().Paused
					_ = e.update(func(c *Config) { c.Paused = paused })
				case <-mSite.ClickedCh:
					_ = s.OpenURL(e.config().Server + "/")
				case <-mQuit.ClickedCh:
					systray.Quit()
					return
				}
			}
		}()
	}, func() { s.cancel() })
}

// showFatal tells the user why the program could not start (there is no console).
func showFatal(msg string) {
	t, _ := syscall.UTF16PtrFromString(appName)
	m, _ := syscall.UTF16PtrFromString(msg)
	windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}
