//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
)

// On macOS and Linux there is no tray yet: the window opens in the default browser and
// the program runs until Ctrl-C. (Used for development; players on a Mac can use
// azdaq-import -watch.)
type plainShell struct {
	url    string
	cancel context.CancelFunc
}

func newShell(dir string, cancel context.CancelFunc) *plainShell { return &plainShell{cancel: cancel} }

func (s *plainShell) OpenURL(u string) error {
	if os.Getenv("AZDAQ_NO_BROWSER") != "" { // tests
		fmt.Println("open:", u)
		return nil
	}
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, u).Start()
}

func (s *plainShell) ShowWindow() {
	if s.url != "" {
		_ = s.OpenURL(s.url)
	}
}
func (s *plainShell) Autostart() *bool              { return nil }
func (s *plainShell) SetAutostart(on bool) error    { return nil }
func (s *plainShell) Quit()                         { s.cancel() }
func (s *plainShell) PickGameFile() (string, error) { return "", nil }
func (s *plainShell) CanSelfUpdate() bool           { return false }
func (s *plainShell) Restart() error                { return nil }
func (s *plainShell) CanPick() bool                 { return false }

func (s *plainShell) Run(ctx context.Context, e *Engine, url string, show bool) {
	s.url = url
	fmt.Println("艾斯达克同步 正在运行，窗口地址：", url)
	if show {
		s.ShowWindow()
	}
	sig, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-sig.Done()
}

func showFatal(msg string) {}
