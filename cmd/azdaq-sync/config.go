package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	appName       = "艾斯达克同步"
	appVersion    = "0.1.3"
	defaultServer = "https://www.azdaq.cn"
	sourceURL     = "https://github.com/azdaq/azdaq-sync"
	// termsVersion is the version of 数据共享说明 (ui/app.js TERMS). Raise it when the text
	// changes in substance: everyone is asked to agree again before uploading continues.
	termsVersion = 1
)

// Config is everything the program remembers between runs. It lives in the user's own
// profile folder (%AppData%\AZDAQ on Windows), readable only by that user.
type Config struct {
	Server   string `json:"server"`
	Token    string `json:"token,omitempty"`    // upload token from the browser sign-in
	Username string `json:"username,omitempty"` // shown in the window; the server knows the account from the token
	Name     string `json:"name,omitempty"`     // game name from the character card; shown instead of Username when set
	WTF      string `json:"wtf,omitempty"`      // game data folder; empty = find it automatically
	// Salt is mixed into the hash that replaces character IDs. It is random per install,
	// so the hash cannot be turned back into a character by trying every ID.
	Salt   string `json:"salt"`
	Paused bool   `json:"paused,omitempty"`
	// Terms is the version of 数据共享说明 the player agreed to; nothing is uploaded and
	// sign-in is refused until it is termsVersion.
	Terms int `json:"terms,omitempty"`
	// NoPrices switches off writing the website's price history into the addon folder
	// (prices.go). On by default: the addon's mouse-over prices need it.
	NoPrices bool `json:"noPrices,omitempty"`
}

func configDir() (string, error) {
	if d := os.Getenv("AZDAQ_CONFIG_DIR"); d != "" { // tests and development
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "AZDAQ"), nil
}

// loadConfig reads the config, creating the folder and a fresh salt on first run.
func loadConfig(dir string) (Config, error) {
	var c Config
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return c, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil && !os.IsNotExist(err) {
		return c, err
	}
	if err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			// A damaged file should not lock the user out: start over, keep the old one.
			_ = os.Rename(filepath.Join(dir, "config.json"), filepath.Join(dir, "config.broken.json"))
			c = Config{}
		}
	}
	if c.Server == "" {
		c.Server = defaultServer
	}
	if s := os.Getenv("AZDAQ_SERVER"); s != "" { // development: point at a local server
		c.Server = s
	}
	if c.Salt == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return c, err
		}
		c.Salt = hex.EncodeToString(raw)
		if err := saveConfig(dir, c); err != nil {
			return c, err
		}
	}
	return c, nil
}

// saveConfig writes the file atomically so a crash never leaves half a config.
func saveConfig(dir string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "config.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "config.json"))
}
