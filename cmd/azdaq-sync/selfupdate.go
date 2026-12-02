package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/azdaq/azdaq-sync/release"
)

// Updating the program itself. New builds come from the AZDAQ website (the same server
// scans are uploaded to), never from anywhere else, and only when the player presses the
// button. A download is installed only if it carries the maintainer's signature for
// exactly that version and file (see package release), and only if it is newer than the
// running program.

// releasePublicKey is the public half of the release key (tools/relsign). The private
// half stays on the maintainer's computer.
const releasePublicKey = "5BKP3g2VpzupP4vX6UPCid1CrnyFRIvjpQEYqGg7ovo="

const appMaxSize = 64 << 20 // the program is ~8 MB

// testReleaseKey replaces the built-in key in tests (which must not use the real one).
var testReleaseKey ed25519.PublicKey

func releaseKey() ed25519.PublicKey {
	if testReleaseKey != nil {
		return testReleaseKey
	}
	b, err := base64.StdEncoding.DecodeString(releasePublicKey)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return b
}

type updateView struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`    // "" = not known (offline, or the site offers no build)
	Available bool   `json:"available"` // a newer build is offered
	Supported bool   `json:"supported"` // this system can update itself
}

// fetchAppInfo asks the website which build of the program is current.
func fetchAppInfo(ctx context.Context, server string) (release.Info, error) {
	var info release.Info
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(server, "/")+"/api/sync-app", nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return info, errors.New("连不上服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return info, nil // the site does not offer the program (yet)
	}
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("服务器返回了 %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&info); err != nil {
		return info, errors.New("服务器的回答看不懂")
	}
	if !strings.HasPrefix(info.URL, "/download/") || strings.Contains(info.URL, "..") || len(info.SHA256) != 64 {
		return release.Info{}, errors.New("服务器的回答不完整")
	}
	return info, nil
}

// refreshApp updates the cached "latest build".
func (e *Engine) refreshApp(ctx context.Context) (release.Info, error) {
	info, err := fetchAppInfo(ctx, e.config().Server)
	if err != nil {
		return info, err
	}
	e.mu.Lock()
	e.app = info
	e.mu.Unlock()
	return info, nil
}

func (e *Engine) updateState(supported bool) updateView {
	e.mu.Lock()
	latest := e.app.Version
	e.mu.Unlock()
	return updateView{Current: appVersion, Latest: latest, Supported: supported,
		Available: supported && release.Newer(latest, appVersion)}
}

// DownloadUpdate fetches the newest build and returns it only when it is newer than this
// program and correctly signed. Nothing is written to disk here.
func (e *Engine) DownloadUpdate(ctx context.Context) (release.Info, []byte, error) {
	info, err := e.refreshApp(ctx)
	if err != nil {
		return info, nil, fmt.Errorf("查不到最新版本：%v", err)
	}
	if !release.Newer(info.Version, appVersion) {
		return info, nil, errors.New("已经是最新版本")
	}
	if info.Size > appMaxSize {
		return info, nil, errors.New("新版本的文件大得不正常，已放弃更新")
	}
	server := strings.TrimRight(e.config().Server, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+info.URL, nil)
	if err != nil {
		return info, nil, err
	}
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	client := &http.Client{} // no overall timeout: the request context bounds it
	resp, err := client.Do(req)
	if err != nil {
		return info, nil, errors.New("下载新版本失败：连不上服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, nil, fmt.Errorf("下载新版本失败：服务器返回了 %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, appMaxSize+1))
	if err != nil {
		return info, nil, errors.New("下载新版本中断，请再试一次")
	}
	if len(data) > appMaxSize {
		return info, nil, errors.New("新版本的文件大得不正常，已放弃更新")
	}
	if err := release.Verify(releaseKey(), info, data); err != nil {
		return info, nil, errors.New("新版本没有通过签名验证，已放弃更新。请稍后再试，或到艾斯达克网站重新下载。")
	}
	return info, data, nil
}

// replaceProgram swaps the file at exe for data. Windows lets a running program be
// renamed (not overwritten), so the old file is moved aside and removed on the next start.
// If anything fails the old program is put back.
func replaceProgram(exe string, data []byte) error {
	fresh, old := exe+".new", exe+".old"
	_ = os.Remove(fresh)
	_ = os.Remove(old)
	if err := os.WriteFile(fresh, data, 0o755); err != nil {
		return updateWriteProblem(err)
	}
	if err := os.Rename(exe, old); err != nil {
		_ = os.Remove(fresh)
		return updateWriteProblem(err)
	}
	if err := os.Rename(fresh, exe); err != nil {
		_ = os.Rename(old, exe)
		_ = os.Remove(fresh)
		return updateWriteProblem(err)
	}
	return nil
}

// cleanupOldProgram removes what replaceProgram left behind (called at start).
func cleanupOldProgram() {
	if exe, err := os.Executable(); err == nil {
		_ = os.Remove(exe + ".old")
		_ = os.Remove(exe + ".new")
	}
}

func updateWriteProblem(err error) error {
	if os.IsPermission(err) {
		return errors.New("没有权限替换程序文件。请把艾斯达克同步放到桌面或“文档”这类自己的文件夹里再更新，或到艾斯达克网站重新下载。")
	}
	return fmt.Errorf("替换程序文件失败：%v", err)
}
