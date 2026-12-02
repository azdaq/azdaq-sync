//go:build windows || darwin

package main

import (
	"context"
	"time"

	"fyne.io/systray"
)

var statusText = map[string]string{
	statusNeedTerms: "需要先同意数据共享说明",
	statusNeedLogin: "还没有登录",
	statusNoGame:    "没有找到游戏文件夹",
	statusPaused:    "已暂停",
	statusWatching:  "正在等待游戏保存数据",
	statusUploading: "正在上传",
	statusRetrying:  "上传失败，稍后重试",
}

// trayHost is what the tray menu needs from the system's shell.
type trayHost interface {
	ShowWindow()
	OpenURL(u string) error
}

// runTray shows the tray (menu bar) icon with its menu and blocks until 退出 is chosen;
// then it calls done. setIcon puts the system's kind of icon in place.
func runTray(ctx context.Context, e *Engine, h trayHost, show bool, setIcon func(), done func()) {
	systray.Run(func() {
		setIcon()
		systray.SetTooltip(appName)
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
			h.ShowWindow()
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
					h.ShowWindow()
				case <-mSync.ClickedCh:
					e.kick()
				case <-mPause.ClickedCh:
					paused := !e.config().Paused
					_ = e.update(func(c *Config) { c.Paused = paused })
				case <-mSite.ClickedCh:
					_ = h.OpenURL(e.config().Server + "/")
				case <-mQuit.ClickedCh:
					systray.Quit()
					return
				}
			}
		}()
	}, done)
}
