// Package model holds the core AZDAQ data types shared by every layer.
package model

import "fmt"

// Copper is an in-game money amount. 1 gold = 100 silver = 10000 copper.
type Copper int64

// Faction identifies which auction house a price was seen in.
type Faction string

const (
	Alliance Faction = "A"
	Horde    Faction = "H"
	Neutral  Faction = "N" // Booty Bay / Gadgetzan / Everlook
	Unknown  Faction = "?" // e.g. Auctionator history recorded before AZDAQ was installed
)

// ParseFaction validates a faction code coming from a request.
func ParseFaction(s string) (Faction, error) {
	switch f := Faction(s); f {
	case Alliance, Horde, Neutral, Unknown:
		return f, nil
	}
	return "", fmt.Errorf("unknown faction %q (want A, H, N or ?)", s)
}

// Source is the addon a snapshot came from.
type Source string

const (
	SourceDungeonsForever Source = "df"
	SourceAuctionator     Source = "au"
	SourceAZDAQ           Source = "az"
)

// Level is one price step of auction depth: Qty units listed at Price each.
type Level struct {
	Price Copper `json:"p"`
	Qty   int    `json:"q"`
}

// ItemObs is what one scan saw for one item.
type ItemObs struct {
	Min   Copper  `json:"p"`           // lowest unit buyout
	Ref   Copper  `json:"r,omitempty"` // robust reference price (fishing orders removed), if the source computed one
	Qty   int     `json:"q"`           // total quantity listed
	Depth []Level `json:"d,omitempty"` // full depth, ascending by price (DungeonsForever only)
}

// Snapshot is one full auction-house scan as uploaded (format v1, see docs/azdaq-sync-design.md).
type Snapshot struct {
	Version  int                `json:"v"`
	ID       string             `json:"id"` // dedupe key: "<observer hash>-<t>"
	Market   string             `json:"mk"` // e.g. "forever:<region>:<ruleset>"
	Faction  Faction            `json:"fx"`
	Time     int64              `json:"t"` // scan time, unix seconds (UTC)
	Source   Source             `json:"src"`
	Observer string             `json:"ob"` // salted hash, never a raw GUID
	Items    map[string]ItemObs `json:"it"` // key: item ID as string
	// Meta carries item names/classes the client reported during the scan (AZDAQ addon only).
	Meta map[string]ItemMeta `json:"meta,omitempty"`
	// Contributor is the account that uploaded it (0 = the site's own import token).
	// Set by the server from the upload token, never read from the body.
	Contributor int64 `json:"-"`
}

// Obs is a single stored observation of one item, flattened from a snapshot.
type Obs struct {
	Time int64
	ItemObs
}

// SeriesKey picks one price series: an item in one auction house.
type SeriesKey struct {
	Market  string
	Faction Faction
	ItemID  int
}

// Item is static item metadata.
type Item struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Category string `json:"cat"`
	Quality  int    `json:"q"`
}

// Candle is one OHLC bar. Time is the bucket start in display time (unix seconds shifted to UTC+8),
// which is what lightweight-charts expects.
type Candle struct {
	Time   int64  `json:"time"`
	Open   Copper `json:"open"`
	High   Copper `json:"high"`
	Low    Copper `json:"low"`
	Close  Copper `json:"close"`
	Volume int    `json:"volume"` // average listed quantity in the bucket
	Scans  int    `json:"scans"`  // how many scans fed this bar
}
