// Package gamedir finds the game's WTF folder, where addons keep their saved data.
package gamedir

import (
	"os"
	"path/filepath"
	"runtime"
)

// Find looks in the usual install locations for the Forever client's WTF folder and
// returns "" when there is none.
func Find() string {
	var roots []string
	switch runtime.GOOS {
	case "darwin":
		roots = []string{"/Applications/World of Warcraft"}
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, filepath.Join(home, "Applications", "World of Warcraft"))
		}
	case "windows":
		roots = append(roots, registryRoots()...) // where the launcher says the game is
		for _, pf := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
			if pf != "" {
				roots = append(roots, filepath.Join(pf, "World of Warcraft"))
			}
		}
		// Players often install on another drive, at the top level or under a games folder.
		for _, drive := range []string{"C", "D", "E", "F", "G"} {
			for _, dir := range []string{"", "Program Files (x86)", "Program Files", "Games", "Game", "游戏"} {
				roots = append(roots, filepath.Join(drive+`:\`, dir, "World of Warcraft"))
			}
		}
	}
	// The program placed inside the game folder (or one of its subfolders) finds it too.
	if exe, err := os.Executable(); err == nil {
		for dir := filepath.Dir(exe); ; dir = filepath.Dir(dir) {
			roots = append([]string{dir}, roots...)
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	for _, r := range roots {
		if p := filepath.Join(r, "WTF"); filepath.Base(r) == "_forever_" && IsDir(p) {
			return p
		}
		for _, flavor := range []string{"_forever_", "_classic_era_", "_classic_"} {
			if p := filepath.Join(r, flavor, "WTF"); IsDir(p) {
				return p
			}
		}
	}
	return ""
}

// FromPath turns something the player pointed at into the WTF folder: the game program
// (Wow.exe), the game folder, a flavor folder (_forever_) or the WTF folder itself.
// It returns "" when no WTF folder is there.
func FromPath(p string) string {
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		p = filepath.Dir(p)
	}
	if !IsDir(p) {
		return ""
	}
	if filepath.Base(p) == "WTF" {
		return p
	}
	for _, sub := range []string{"WTF", filepath.Join("_forever_", "WTF"), filepath.Join("_classic_era_", "WTF"), filepath.Join("_classic_", "WTF")} {
		if d := filepath.Join(p, sub); IsDir(d) {
			return d
		}
	}
	return ""
}

// IsDir reports whether p exists and is a folder.
func IsDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
