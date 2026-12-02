// azdaq-sync is the AZDAQ sync program with a window: it sits in the system tray, watches
// the game's saved addon data and uploads new auction-house scans to the AZDAQ website.
//
// What it reads: only AZDAQ.lua, Auctionator.lua and DungeonsForeverProf.lua in the game's
// WTF/Account/<account>/SavedVariables folders. It never touches the running game and
// never changes the game itself; the one thing it writes in the game folder is the AZDAQ
// addon, when the player presses 安装插件. What leaves the computer: item prices, quantities, item names
// and tooltips, and a salted hash in place of the character ID.
//
// Flags: -background starts without opening the window (used by "start with Windows").
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	background := flag.Bool("background", false, "start in the tray without opening the window")
	flag.Parse()

	dir, err := configDir()
	if err != nil {
		fatal("找不到保存设置的文件夹：" + err.Error())
	}
	cfg, err := loadConfig(dir)
	if err != nil {
		fatal("读不了设置：" + err.Error())
	}
	cleanupOldProgram() // the previous version, left behind by an update
	if wakeRunningInstance(dir) {
		return // the running copy shows its window
	}

	ctx, cancel := context.WithCancel(context.Background())
	sh := newShell(dir, cancel)
	e := newEngine(dir, cfg, sh.OpenURL)
	ui, err := startWebUI(e, sh)
	if err != nil {
		fatal("启动窗口失败：" + err.Error())
	}
	_ = ui.writeInstance(dir)
	defer os.Remove(filepath.Join(dir, "instance.json"))

	go e.Run(ctx)
	go e.addonLoop(ctx)
	sh.Run(ctx, e, ui.URL(), !*background) // blocks until quit
	cancel()
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "azdaq-sync: "+msg)
	showFatal(msg)
	os.Exit(1)
}
