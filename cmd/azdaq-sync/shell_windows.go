//go:build windows

package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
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
			fmt.Sprintf("--window-size=%d,%d", windowW, windowH),
			"--no-first-run", "--no-default-browser-check", "--disable-sync")
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
			go lockWindowSize()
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

// CanSelfUpdate: Windows lets a running program file be renamed, which is all an update needs.
func (s *winShell) CanSelfUpdate() bool { return releaseKey() != nil }

// Restart starts the program file again (after an update it is the new version) and ends
// this copy. The new copy opens its window so the player sees the update happened.
func (s *winShell) Restart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := exec.Command(exe).Start(); err != nil {
		return err
	}
	systray.Quit()
	return nil
}

var statusText = map[string]string{
	statusNeedTerms: "需要先同意数据共享说明",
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

/* ---------- a window of fixed size ---------- */

// The window's outer size in DIPs (ui/app.js keeps the same numbers).
const windowW, windowH = 440, 600

// lockWindowSize takes the resizable border and the maximize button off our window, so
// it keeps the size the page was designed for. The browser creates the window a moment
// after it starts, so this looks for it for a few seconds: a top-level browser window
// ("Chrome_WidgetWin_1") whose title is the program's name. The page also snaps itself
// back if it is resized anyway (ui/app.js).
func lockWindowSize() {
	lockOnce.Do(func() { lockCB = windows.NewCallback(lockOne) }) // callbacks are never freed: make one
	enum := windows.NewLazySystemDLL("user32.dll").NewProc("EnumWindows")
	for i := 0; i < 40; i++ { // ~10 s
		time.Sleep(250 * time.Millisecond)
		enum.Call(lockCB, 0)
	}
}

var (
	lockOnce sync.Once
	lockCB   uintptr
)

// lockOne is the EnumWindows callback: it fixes the size of h if h is our window.
func lockOne(h, _ uintptr) uintptr {
	user32 := windows.NewLazySystemDLL("user32.dll")
	className := user32.NewProc("GetClassNameW")
	text := user32.NewProc("GetWindowTextW")
	visible := user32.NewProc("IsWindowVisible")
	getLong := user32.NewProc("GetWindowLongPtrW")
	setLong := user32.NewProc("SetWindowLongPtrW")
	setPos := user32.NewProc("SetWindowPos")
	const (
		gwlStyle       = ^uintptr(15) // GWL_STYLE = -16
		wsThickFrame   = 0x00040000
		wsMaximizeBox  = 0x00010000
		swpNoSize      = 0x0001
		swpNoMove      = 0x0002
		swpNoZOrder    = 0x0004
		swpNoActivate  = 0x0010
		swpFrameChange = 0x0020
	)
	str := func(p *windows.LazyProc, h uintptr) string {
		buf := make([]uint16, 256)
		n, _, _ := p.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return syscall.UTF16ToString(buf[:n])
	}
	if v, _, _ := visible.Call(h); v == 0 {
		return 1
	}
	if str(className, h) != "Chrome_WidgetWin_1" || !strings.HasPrefix(str(text, h), appName) {
		return 1
	}
	style, _, _ := getLong.Call(h, gwlStyle)
	if style&(wsThickFrame|wsMaximizeBox) != 0 {
		setLong.Call(h, gwlStyle, style&^(wsThickFrame|wsMaximizeBox))
		setPos.Call(h, 0, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoZOrder|swpNoActivate|swpFrameChange)
	}
	return 1
}

/* ---------- "choose Wow.exe" dialog ---------- */

// openFileName is the Win32 OPENFILENAMEW structure.
type openFileName struct {
	structSize    uint32
	owner         uintptr
	instance      uintptr
	filter        *uint16
	customFilter  *uint16
	maxCustFilter uint32
	filterIndex   uint32
	file          *uint16
	maxFile       uint32
	fileTitle     *uint16
	maxFileTitle  uint32
	initialDir    *uint16
	title         *uint16
	flags         uint32
	fileOffset    uint16
	fileExtension uint16
	defExt        *uint16
	custData      uintptr
	hook          uintptr
	templateName  *uint16
	reserved1     unsafe.Pointer
	reserved2     uint32
	flagsEx       uint32
}

func (s *winShell) CanPick() bool { return true }

// PickGameFile shows the standard "Open" dialog, filtered to Wow*.exe. It returns "" when
// the user cancels.
func (s *winShell) PickGameFile() (string, error) {
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		runtime.LockOSThread() // the dialog runs its own message loop on this thread
		defer runtime.UnlockOSThread()
		// "label\0pattern\0label\0pattern\0\0"
		filter := utf16.Encode([]rune("魔兽世界程序 (Wow*.exe)\x00Wow*.exe\x00所有程序 (*.exe)\x00*.exe\x00\x00"))
		title, _ := syscall.UTF16PtrFromString("选择游戏安装文件夹里的 Wow.exe")
		buf := make([]uint16, 1024)
		user32 := windows.NewLazySystemDLL("user32.dll")
		owner, _, _ := user32.NewProc("GetForegroundWindow").Call() // our window: keeps the dialog on top of it
		ofn := openFileName{
			owner: owner, filter: &filter[0], file: &buf[0], maxFile: uint32(len(buf)), title: title,
			// OFN_EXPLORER | OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR | OFN_HIDEREADONLY
			flags: 0x00080000 | 0x00001000 | 0x00000800 | 0x00000008 | 0x00000004,
		}
		ofn.structSize = uint32(unsafe.Sizeof(ofn))
		comdlg := windows.NewLazySystemDLL("comdlg32.dll")
		ok, _, _ := comdlg.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&ofn)))
		if ok == 0 {
			code, _, _ := comdlg.NewProc("CommDlgExtendedError").Call()
			if code != 0 {
				done <- result{err: fmt.Errorf("系统对话框出错（代码 %#x）", code)}
				return
			}
			done <- result{} // cancelled
			return
		}
		done <- result{path: syscall.UTF16ToString(buf)}
	}()
	r := <-done
	return r.path, r.err
}
