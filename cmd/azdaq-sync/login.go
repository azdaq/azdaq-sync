package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Signing in happens in the browser, on the AZDAQ website: this program never sees the
// account password. It asks the server for a short code, opens the site's confirmation
// page, and waits until the signed-in user approves; the server then hands over an
// upload token (which can only upload scans).

type pendingLogin struct {
	code    string
	url     string
	expires time.Time
	err     string
	cancel  context.CancelFunc
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

func postJSON(ctx context.Context, url string, in, out any) (int, string, error) {
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return resp.StatusCode, e.Error, nil
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, "", err
		}
	}
	return resp.StatusCode, "", nil
}

// StartLogin begins a browser sign-in (replacing one in progress) and opens the page.
func (e *Engine) StartLogin() error {
	if e.config().Terms < termsVersion {
		return errors.New("请先阅读并同意《数据共享说明》，再登录。")
	}
	server := strings.TrimRight(e.config().Server, "/")
	ctx, cancel := context.WithCancel(context.Background())
	var start struct {
		Code      string `json:"code"`
		Secret    string `json:"secret"`
		ExpiresIn int    `json:"expiresIn"`
	}
	code, msg, err := postJSON(ctx, server+"/api/link/start", struct{}{}, &start)
	switch {
	case err != nil:
		cancel()
		return errors.New("连不上 " + server + "，请检查网络后再试。")
	case code != http.StatusCreated || start.Code == "" || start.Secret == "":
		cancel()
		if msg == "" {
			msg = fmt.Sprintf("服务器返回了 %d", code)
		}
		return errors.New(msg)
	}
	p := &pendingLogin{
		code: start.Code, url: server + "/#link-" + start.Code,
		expires: time.Now().Add(time.Duration(start.ExpiresIn) * time.Second), cancel: cancel,
	}
	e.mu.Lock()
	if e.login != nil {
		e.login.cancel()
	}
	e.login = p
	e.mu.Unlock()
	if e.openURL != nil {
		_ = e.openURL(p.url) // the window also shows the link, in case no browser opened
	}
	go e.pollLogin(ctx, p, server, start.Secret)
	return nil
}

// CancelLogin stops waiting for the browser.
func (e *Engine) CancelLogin() {
	e.mu.Lock()
	if e.login != nil {
		e.login.cancel()
		e.login = nil
	}
	e.mu.Unlock()
}

func (e *Engine) pollLogin(ctx context.Context, p *pendingLogin, server, secret string) {
	t := time.NewTicker(2500 * time.Millisecond)
	defer t.Stop()
	fail := func(msg string) {
		e.mu.Lock()
		if e.login == p {
			p.err = msg
		}
		e.mu.Unlock()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Now().After(p.expires) {
			fail("验证码已过期，请重新点“登录”。")
			return
		}
		var out struct {
			Status   string `json:"status"`
			Token    string `json:"token"`
			Username string `json:"username"`
		}
		code, msg, err := postJSON(ctx, server+"/api/link/poll", map[string]string{"secret": secret}, &out)
		switch {
		case err != nil:
			continue // network hiccup: keep waiting
		case code == http.StatusNotFound:
			fail("验证码已过期，请重新点“登录”。")
			return
		case code != http.StatusOK:
			if code == http.StatusTooManyRequests {
				continue
			}
			fail(msg)
			return
		}
		if out.Status != "approved" || out.Token == "" {
			continue
		}
		e.mu.Lock()
		if e.login == p {
			e.login = nil
		}
		e.rejected = false
		e.mu.Unlock()
		_ = e.update(func(c *Config) { c.Token, c.Username, c.Name = out.Token, out.Username, "" })
		e.logf("ok", "已登录账号 %s。", out.Username)
		e.refreshWho(ctx)
		return
	}
}

// AcceptTerms records that the player agreed to the current 数据共享说明.
func (e *Engine) AcceptTerms() error {
	if err := e.update(func(c *Config) { c.Terms = termsVersion }); err != nil {
		return err
	}
	e.logf("ok", "已同意《数据共享说明》（第 %d 版）。", termsVersion)
	return nil
}

// Logout forgets the token on this computer. (The token itself stays valid on the server
// until the user deletes it on the website; the window says so.)
func (e *Engine) Logout() error {
	e.CancelLogin()
	e.mu.Lock()
	e.rejected = false
	e.client, e.clientKey = nil, ""
	e.mu.Unlock()
	e.logf("", "已退出登录，停止上传。")
	return e.update(func(c *Config) { c.Token, c.Username, c.Name = "", "", "" })
}

// refreshWho asks the server which account the saved token belongs to and what game name
// its character card has, so the window can greet the player by that name. The name can
// change on the website at any time, hence this runs now and then; failures are ignored
// (a rejected token is noticed by the next upload).
func (e *Engine) refreshWho(ctx context.Context) {
	cfg := e.config()
	if cfg.Token == "" {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Server, "/")+"/api/upload/whoami", nil)
	if err != nil {
		return
	}
	req.Header.Set("X-Upload-Token", cfg.Token)
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return // an older server (404) or a rejected token: keep what we have
	}
	var out struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out) != nil || out.Username == "" {
		return
	}
	if len([]rune(out.Name)) > 40 {
		out.Name = ""
	}
	if out.Username == cfg.Username && out.Name == cfg.Name {
		return
	}
	e.mu.Lock()
	same := e.cfg.Token == cfg.Token // signed out or in again meanwhile: not ours to write
	if same {
		e.cfg.Username, e.cfg.Name = out.Username, out.Name
	}
	saved := e.cfg
	e.mu.Unlock()
	if same {
		_ = saveConfig(e.dir, saved)
	}
}
