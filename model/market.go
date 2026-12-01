package model

import (
	"sort"
	"strings"
)

// MarketFaction summarises one auction house (market + faction) that has data.
type MarketFaction struct {
	Market    string  `json:"-"`
	Faction   Faction `json:"faction"`
	Snapshots int     `json:"snapshots"`
	LastScan  int64   `json:"lastScan"` // unix seconds
}

// Market is one entry of the market picker.
type Market struct {
	Key      string          `json:"key"`
	Label    string          `json:"label"`
	Sample   bool            `json:"sample"`
	LastScan int64           `json:"lastScan"`
	Factions []MarketFaction `json:"factions"`
}

// GroupMarkets turns per-faction rows into picker entries, most recently scanned first.
func GroupMarkets(rows []MarketFaction) []Market {
	byKey := map[string]*Market{}
	var order []string
	for _, r := range rows {
		m := byKey[r.Market]
		if m == nil {
			m = &Market{Key: r.Market, Label: MarketLabel(r.Market)}
			byKey[r.Market] = m
			order = append(order, r.Market)
		}
		m.Factions = append(m.Factions, r)
		m.LastScan = max(m.LastScan, r.LastScan)
	}
	out := make([]Market, 0, len(order))
	for _, k := range order {
		m := byKey[k]
		sort.Slice(m.Factions, func(i, j int) bool { return factionOrder(m.Factions[i].Faction) < factionOrder(m.Factions[j].Faction) })
		out = append(out, *m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastScan != out[j].LastScan {
			return out[i].LastScan > out[j].LastScan
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func factionOrder(f Faction) int { return strings.Index("AHN?", string(f)) }

// Region numbers as returned by the game's GetCurrentRegion().
var regionNames = map[string]string{"1": "美服", "2": "韩服", "3": "欧服", "4": "台服", "5": "国服"}

// MarketLabel turns a market key into a name people recognise.
//
//	forever:5:100          → 国服 · PvP        (rule bits: PvP, RP, hardcore)
//	forever:sample:pvp     → 示例市场
//	auctionator:Nightslayer → Nightslayer（Auctionator）
func MarketLabel(key string) string {
	parts := strings.Split(key, ":")
	switch {
	case len(parts) == 3 && parts[0] == "forever" && parts[1] == "sample":
		return "示例市场"
	case len(parts) == 3 && parts[0] == "forever":
		region := regionNames[parts[1]]
		if region == "" {
			region = "区域 " + parts[1]
		}
		return region + " · " + rulesLabel(parts[2])
	case len(parts) == 2 && parts[0] == "auctionator":
		return parts[1] + "（Auctionator）"
	}
	return key
}

func rulesLabel(bits string) string {
	if len(bits) != 3 {
		return bits
	}
	var out []string
	if bits[0] == '1' {
		out = append(out, "PvP")
	}
	if bits[1] == '1' {
		out = append(out, "RP")
	}
	if bits[2] == '1' {
		out = append(out, "硬核")
	}
	if len(out) == 0 || (len(out) == 1 && out[0] == "RP") {
		out = append([]string{"PvE"}, out...)
	}
	return strings.Join(out, " · ")
}
