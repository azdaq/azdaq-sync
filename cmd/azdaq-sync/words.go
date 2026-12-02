package main

import "runtime"

// Words that differ between systems, used in messages and sent to the window.
var (
	gameApp  = "Wow.exe" // what the player points at to say where the game is
	trayName = "系统托盘"    // where the program's icon lives
	trayIcon = "托盘图标"    // that icon
	windowW  = 440       // the window's outer size (ui/app.js keeps the same numbers)
	windowH  = 600
)

func init() {
	if runtime.GOOS == "darwin" {
		gameApp, trayName, trayIcon = "“魔兽世界”程序", "菜单栏", "菜单栏图标"
	}
}
