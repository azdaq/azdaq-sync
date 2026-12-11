package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Installing the AZDAQ addon for the player: the program asks the website which addon
// version is current, downloads that zip, checks it against the checksum the site gave,
// and puts the AZDAQ folder into the game's Interface/AddOns. This is the only time the
// program writes program files inside the game folder, and only when the player presses
// the button. (The price history in AZDAQ/Data.lua is data, written by prices.go.)

const (
	addonName      = "AZDAQ"
	addonMaxZip    = 8 << 20 // the addon is ~12 KB; anything near this is not our addon
	addonMaxFile   = 4 << 20
	addonCheckFreq = 30 * time.Minute
	pricesRetry    = time.Minute // until the first price history is written (see addonLoop)
)

// addonInfo is what GET /api/addon returns.
type addonInfo struct {
	Version string `json:"version"`
	URL     string `json:"url"` // path on the same server, e.g. /download/AZDAQ-0.4.2.zip
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

type addonView struct {
	Folder    string `json:"folder"`    // the game's AddOns folder ("" = unknown)
	Installed string `json:"installed"` // version in that folder ("" = not installed)
	Latest    string `json:"latest"`    // version the website offers ("" = not known yet)
}

// addonsDir is the AddOns folder next to a WTF folder: <game>/_forever_/Interface/AddOns.
// It returns "" when wtf is not a WTF folder (the player pointed at an account folder).
func addonsDir(wtf string) string {
	if wtf == "" || filepath.Base(wtf) != "WTF" {
		return ""
	}
	return filepath.Join(filepath.Dir(wtf), "Interface", "AddOns")
}

var tocVersion = regexp.MustCompile(`(?m)^##\s*Version:\s*(\S+)`)

// installedAddon reads the version from <AddOns>/AZDAQ/AZDAQ.toc ("" = not installed).
func installedAddon(addons string) string {
	if addons == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(addons, addonName, addonName+".toc"))
	if err != nil {
		return ""
	}
	if m := tocVersion.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return "?" // installed, but the version line is missing
}

// fetchAddonInfo asks the website which addon version is current.
func fetchAddonInfo(ctx context.Context, server string) (addonInfo, error) {
	var info addonInfo
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(server, "/")+"/api/addon", nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return info, errors.New("连不上服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("服务器返回了 %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&info); err != nil {
		return info, errors.New("服务器的回答看不懂")
	}
	if info.Version == "" || len(info.SHA256) != 64 || !strings.HasPrefix(info.URL, "/download/") || strings.Contains(info.URL, "..") {
		return info, errors.New("服务器的回答不完整")
	}
	return info, nil
}

// refreshAddon updates the cached "latest version" when it is older than addonCheckFreq.
func (e *Engine) refreshAddon(ctx context.Context, force bool) (addonInfo, error) {
	e.mu.Lock()
	info, at, server := e.addon, e.addonAt, e.cfg.Server
	e.mu.Unlock()
	if !force && info.Version != "" && time.Since(at) < addonCheckFreq {
		return info, nil
	}
	fresh, err := fetchAddonInfo(ctx, server)
	if err != nil {
		return info, err
	}
	e.mu.Lock()
	e.addon, e.addonAt = fresh, time.Now()
	e.mu.Unlock()
	return fresh, nil
}

// addonLoop keeps the "latest version" of the addon and of the program itself reasonably
// fresh while the program runs.
func (e *Engine) addonLoop(ctx context.Context) {
	for {
		_, _ = e.refreshAddon(ctx, false)
		_, _ = e.refreshApp(ctx)
		e.refreshWho(ctx)
		// Right after start the saved files may not have been found yet, and a player who
		// has just installed the addon has not logged in with it: look again a few times
		// before falling back to the half-hour rhythm.
		for try := 0; ; try++ {
			_, err := e.refreshPrices(ctx)
			if err != nil && ctx.Err() == nil {
				e.logf("warn", "游戏内价格数据没有更新：%v。稍后自动重试。", err)
			}
			if v := e.pricesState(); err != nil || v.At != 0 || !v.On || !v.Ready || try >= 9 {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(pricesRetry):
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(addonCheckFreq):
		}
	}
}

func (e *Engine) addonState() addonView {
	e.mu.Lock()
	wtf, cfgWTF, latest := e.wtf, e.cfg.WTF, e.addon.Version
	e.mu.Unlock()
	if wtf == "" {
		wtf = cfgWTF
	}
	dir := addonsDir(wtf)
	return addonView{Folder: dir, Installed: installedAddon(dir), Latest: latest}
}

// InstallAddon downloads the current addon and installs (or replaces) it. It returns the
// installed version.
func (e *Engine) InstallAddon(ctx context.Context) (string, error) {
	st := e.addonState()
	if st.Folder == "" {
		return "", errors.New("还不知道游戏装在哪里。请先在“设置”里选一下游戏的 " + gameApp + "。")
	}
	info, err := e.refreshAddon(ctx, true)
	if err != nil {
		return "", fmt.Errorf("查不到最新的插件版本：%v", err)
	}
	server := strings.TrimRight(e.config().Server, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+info.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", errors.New("下载插件失败：连不上服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载插件失败：服务器返回了 %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, addonMaxZip+1))
	if err != nil {
		return "", errors.New("下载插件中断，请再试一次")
	}
	if len(data) > addonMaxZip {
		return "", errors.New("下载到的文件大得不正常，已放弃安装")
	}
	if sum := sha256.Sum256(data); !strings.EqualFold(hex.EncodeToString(sum[:]), info.SHA256) {
		return "", errors.New("下载到的文件和服务器公布的校验值不一致，已放弃安装")
	}
	if err := installAddonZip(data, st.Folder); err != nil {
		return "", err
	}
	got := installedAddon(st.Folder)
	e.logf("ok", "已安装艾斯达克插件 %s。重启游戏后生效。", got)
	return got, nil
}

// installAddonZip unpacks the AZDAQ folder of the zip into addons, replacing an existing
// AZDAQ folder only after everything was written successfully.
func installAddonZip(data []byte, addons string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return errors.New("下载到的不是有效的压缩包，已放弃安装")
	}
	if err := os.MkdirAll(addons, 0o755); err != nil {
		return writeProblem(err)
	}
	fresh := filepath.Join(addons, addonName+".azdaq-new")
	old := filepath.Join(addons, addonName+".azdaq-old")
	target := filepath.Join(addons, addonName)
	_ = os.RemoveAll(fresh) // left over from an interrupted install
	_ = os.RemoveAll(old)
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return writeProblem(err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(fresh)
		}
	}()

	files := 0
	for _, f := range zr.File {
		// Zip names always use "/". Only plain files below "AZDAQ/" are accepted; anything
		// that tries to leave the folder (.., absolute paths, drive letters, backslashes,
		// links) makes the whole archive untrustworthy.
		name := f.Name
		if strings.HasSuffix(name, "/") {
			continue
		}
		rel, inside := strings.CutPrefix(name, addonName+"/")
		if !inside || rel == "" || path.Clean(rel) != rel || strings.HasPrefix(rel, "/") ||
			strings.ContainsAny(rel, `\:`) || strings.Contains(rel, "..") || !f.Mode().IsRegular() {
			return errors.New("压缩包里有不属于插件的内容，已放弃安装")
		}
		if f.UncompressedSize64 > addonMaxFile {
			return errors.New("压缩包里的文件大得不正常，已放弃安装")
		}
		dst := filepath.Join(fresh, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return writeProblem(err)
		}
		if err := writeZipFile(f, dst); err != nil {
			return err
		}
		files++
	}
	if files == 0 || !exists(filepath.Join(fresh, addonName+".toc")) {
		return errors.New("压缩包里没有艾斯达克插件，已放弃安装")
	}

	// Swap: keep the old folder until the new one is in place, put it back if that fails.
	hadOld := exists(target)
	if hadOld {
		if err := os.Rename(target, old); err != nil {
			return writeProblem(err)
		}
	}
	if err := os.Rename(fresh, target); err != nil {
		if hadOld {
			_ = os.Rename(old, target)
		}
		return writeProblem(err)
	}
	ok = true
	_ = os.RemoveAll(old)
	return nil
}

func writeZipFile(f *zip.File, dst string) error {
	src, err := f.Open()
	if err != nil {
		return errors.New("压缩包损坏，已放弃安装")
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return writeProblem(err)
	}
	n, err := io.Copy(out, io.LimitReader(src, addonMaxFile+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return errors.New("压缩包损坏，已放弃安装")
	}
	if n > addonMaxFile {
		return errors.New("压缩包里的文件大得不正常，已放弃安装")
	}
	return nil
}

// writeProblem explains a failed write in the game folder in the player's terms.
func writeProblem(err error) error {
	if os.IsPermission(err) {
		return errors.New("没有权限写入游戏的插件文件夹。请关闭游戏后重试；如果游戏装在 Program Files 里，请右键“以管理员身份运行”本程序再安装。")
	}
	return fmt.Errorf("写入游戏的插件文件夹失败（游戏开着的话先关掉再试）：%v", err)
}
