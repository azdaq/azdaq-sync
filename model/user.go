package model

import "time"

// User is an AZDAQ account. MVP: username + password only.
type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"createdAt"`
}

// Prefs are per-user display settings. Empty fields mean "use the site default".
type Prefs struct {
	Faction   Faction `json:"faction,omitempty"`   // A / H / N
	Color     string  `json:"color,omitempty"`     // cn (red up) / west (green up)
	Theme     string  `json:"theme,omitempty"`     // light / dark / auto
	PriceMode string  `json:"priceMode,omitempty"` // trimmed / min
	Market    string  `json:"market,omitempty"`    // market key last viewed
}

// RecentView is one entry of browsing history.
type RecentView struct {
	ItemID   int     `json:"item"`
	Market   string  `json:"market,omitempty"`
	Faction  Faction `json:"faction"`
	ViewedAt int64   `json:"t"` // unix milliseconds, same as the front end's Date.now()
}

// Limits for per-user lists.
const (
	MaxFavorites = 500
	MaxRecent    = 30
)

// UploadToken describes a user's personal upload token. The token itself is shown once,
// when it is made, and stored only as a hash.
type UploadToken struct {
	Hint      string     `json:"hint"` // first characters, so the user can tell which token is active
	CreatedAt time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
}

// Contribution counts the scans one user has uploaded.
type Contribution struct {
	Scans    int   `json:"scans"`
	LastScan int64 `json:"lastScan,omitempty"` // scan time of the newest one, unix seconds
}
