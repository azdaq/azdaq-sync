package model

import "testing"

func TestMarketLabel(t *testing.T) {
	for key, want := range map[string]string{
		"forever:5:100":           "国服 · PvP",
		"forever:5:000":           "国服 · PvE",
		"forever:5:010":           "国服 · PvE · RP",
		"forever:3:101":           "欧服 · PvP · 硬核",
		"forever:9:100":           "区域 9 · PvP",
		"forever:sample:pvp":      "示例市场",
		"auctionator:Nightslayer": "Nightslayer（Auctionator）",
		"something-else":          "something-else",
	} {
		if got := MarketLabel(key); got != want {
			t.Errorf("MarketLabel(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestGroupMarkets(t *testing.T) {
	got := GroupMarkets([]MarketFaction{
		{Market: "old", Faction: "N", Snapshots: 1, LastScan: 50},
		{Market: "new", Faction: "H", Snapshots: 2, LastScan: 300},
		{Market: "new", Faction: "A", Snapshots: 3, LastScan: 200},
		{Market: "new", Faction: "?", Snapshots: 1, LastScan: 100},
	})
	if len(got) != 2 || got[0].Key != "new" || got[0].LastScan != 300 {
		t.Fatalf("order = %+v, want newest market first", got)
	}
	f := got[0].Factions
	if len(f) != 3 || f[0].Faction != "A" || f[1].Faction != "H" || f[2].Faction != "?" {
		t.Errorf("factions = %+v, want A, H, ? order", f)
	}
}
