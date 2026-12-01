package importer

import (
	"fmt"
	"sort"
	"strings"

	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/savedvars"
)

// DungeonsForever keeps only the latest full scan per market in
// DungeonsForeverProfDB.prof.auctionFullScans[<market key>], snapshot format v4:
//
//	{ v=4, c=true, s="client-auction-results", t=<scan time>, mk=<market key>, ob=<character GUID>,
//	  items = { [itemID] = { p=<robust price>, q=<qty>, d={ {unitPrice, qty}, ... } } },  -- profession items
//	  ref   = { [itemID] = { p=<robust price>, q=<qty> } } }                             -- everything else
//
// Market keys look like "rules:1:forever:<region>:<pvp><rp><hardcore>:<Alliance|Horde>".
// Unit prices are buyout/count and may be fractional; they are rounded to whole copper.

// Version 3 stores items the same way (p, q, d) but has no separate "ref" list;
// DungeonsForever upgrades v3 to v4 in memory and rewrites it after the next scan.
var dfSnapshotVersions = map[int64]bool{3: true, 4: true}

// ParseDFMarket splits a DungeonsForever market key into an AZDAQ market and faction.
func ParseDFMarket(mk string) (market string, f model.Faction, err error) {
	parts := strings.Split(mk, ":")
	if len(parts) != 6 || parts[0] != "rules" || parts[2] != "forever" {
		return "", "", fmt.Errorf("unrecognised market key %q", mk)
	}
	switch parts[5] {
	case "Alliance":
		f = model.Alliance
	case "Horde":
		f = model.Horde
	default:
		return "", "", fmt.Errorf("unknown faction in market key %q", mk)
	}
	return "forever:" + trimMarketPart(parts[3]) + ":" + trimMarketPart(parts[4]), f, nil
}

// FromDungeonsForever converts every stored full scan into one snapshot.
func FromDungeonsForever(db savedvars.Table, opt Options) ([]model.Snapshot, []string) {
	var out []model.Snapshot
	var warn []string
	scans := db.Sub("prof").Sub("auctionFullScans")
	if scans == nil {
		return nil, []string{"no auction scans found (open the auction house and run a full scan in game, then /reload)"}
	}
	keys := make([]string, 0, len(scans))
	for k := range scans {
		if s, ok := k.(string); ok {
			keys = append(keys, s)
		}
	}
	sort.Strings(keys)
	for _, mk := range keys {
		batch := scans.Sub(mk)
		snap, w, err := dfBatch(mk, batch, opt)
		warn = append(warn, w...)
		if err != nil {
			warn = append(warn, mk+": skipped: "+err.Error())
			continue
		}
		out = append(out, snap)
	}
	return out, warn
}

func dfBatch(mk string, b savedvars.Table, opt Options) (model.Snapshot, []string, error) {
	var warn []string
	if b == nil {
		return model.Snapshot{}, nil, fmt.Errorf("not a table")
	}
	if v, _ := toInt(b["v"]); !dfSnapshotVersions[v] {
		return model.Snapshot{}, nil, fmt.Errorf("snapshot format v%v not supported (want v3 or v4)", b["v"])
	}
	if b["c"] != true {
		return model.Snapshot{}, nil, fmt.Errorf("scan was not completed")
	}
	t, ok := toInt(b["t"])
	if !ok || t <= 0 || t > opt.Now.Unix()+600 {
		return model.Snapshot{}, nil, fmt.Errorf("bad scan time %v", b["t"])
	}
	key := mk
	if s, ok := b["mk"].(string); ok && s != "" {
		key = s
	}
	market, faction, err := ParseDFMarket(key)
	if err != nil {
		return model.Snapshot{}, nil, err
	}
	ob, _ := b["ob"].(string)
	observer := HashObserver(opt.Salt, ob)
	snap := model.Snapshot{
		Version: 1, ID: fmt.Sprintf("df-%s-%d", observer, t), Market: market, Faction: faction,
		Time: t, Source: model.SourceDungeonsForever, Observer: observer, Items: map[string]model.ItemObs{},
	}
	bad := 0
	for _, part := range []string{"items", "ref"} {
		for k, v := range b.Sub(part) {
			id, ok := itemKey(k)
			it, isTable := v.(savedvars.Table)
			if !ok || !isTable {
				bad++
				continue
			}
			obs, ok := dfItem(it)
			if !ok {
				bad++
				continue
			}
			if obs.Qty == 0 {
				continue // listed in the scan but nothing on sale
			}
			snap.Items[fmt.Sprint(id)] = obs
		}
	}
	if bad > 0 {
		warn = append(warn, fmt.Sprintf("%s: %s with unreadable data skipped", mk, plural(bad, "items")))
	}
	if len(snap.Items) == 0 {
		return model.Snapshot{}, warn, fmt.Errorf("no items with listings")
	}
	return snap, warn, nil
}

func dfItem(it savedvars.Table) (model.ItemObs, bool) {
	qty, ok := toInt(it["q"])
	if !ok || qty < 0 {
		return model.ItemObs{}, false
	}
	if qty == 0 {
		return model.ItemObs{}, true
	}
	ref, ok := copper(it["p"])
	if !ok {
		return model.ItemObs{}, false
	}
	obs := model.ItemObs{Ref: ref, Min: ref, Qty: int(qty)}
	d := it.Sub("d")
	for i := int64(1); i <= int64(len(d)); i++ {
		lv := d.Sub(i)
		p, okP := copper(lv.Get(1))
		q, okQ := toInt(lv.Get(2))
		if lv == nil || !okP || !okQ || q <= 0 {
			return model.ItemObs{}, false
		}
		// Rounding can merge two adjacent fractional prices; keep levels strictly ascending.
		if n := len(obs.Depth); n > 0 && obs.Depth[n-1].Price == p {
			obs.Depth[n-1].Qty += int(q)
			continue
		}
		obs.Depth = append(obs.Depth, model.Level{Price: p, Qty: int(q)})
	}
	if len(obs.Depth) > 0 {
		obs.Min = obs.Depth[0].Price
	}
	return obs, true
}
