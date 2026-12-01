package importer

import (
	"fmt"
	"strconv"

	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/savedvars"
)

// Our own addon (addon/AZDAQ) stores AZDAQ_DB = { format = 1, settings = {...}, snapshots = { ... } }.
// Each snapshot is already close to the upload format:
//
//	{ v=1, t=<scan time>, mk="forever:<region>:<rules>", fx="A"|"H"|"N", ob=<character GUID>,
//	  src="az", via="azdaq"|"other addon", rows=<listings read>, n=<items>,
//	  items = { [itemID] = { p=<lowest price>, q=<total qty>, d={ {price, qty}, ... } } } }
//
// Prices are whole copper; depth is cut to the cheapest few levels (setting maxDepth).

const azdaqFormat = 1

// FromAZDAQ converts the addon's saved scans.
func FromAZDAQ(db savedvars.Table, opt Options) ([]model.Snapshot, []string) {
	if f, _ := toInt(db["format"]); f != azdaqFormat {
		return nil, []string{fmt.Sprintf("AZDAQ_DB format %v not supported (want %d); update azdaq-import", db["format"], azdaqFormat)}
	}
	list := db.Sub("snapshots")
	var out []model.Snapshot
	var warn []string
	for i := int64(1); i <= int64(len(list)); i++ {
		s := list.Sub(i)
		snap, w, err := azSnapshot(s, opt)
		warn = append(warn, w...)
		if err != nil {
			warn = append(warn, fmt.Sprintf("scan #%d skipped: %v", i, err))
			continue
		}
		out = append(out, snap)
	}
	if len(list) == 0 {
		warn = append(warn, "no scans saved yet (scan the auction house in game, then /reload)")
	}
	attachTooltips(out, db.Sub("tooltips"))
	return out, warn
}

// attachTooltips puts each item's tooltip (saved once per item in AZDAQ_DB.tooltips) on
// the newest scan that has a name for that item, so it is uploaded once, not with every scan.
func attachTooltips(snaps []model.Snapshot, tips savedvars.Table) {
	if len(tips) == 0 {
		return
	}
	done := map[string]bool{}
	for i := len(snaps) - 1; i >= 0; i-- {
		for id, m := range snaps[i].Meta {
			if done[id] {
				continue
			}
			n, err := strconv.Atoi(id)
			if err != nil {
				continue
			}
			lines := tooltipLines(tips.Sub(int64(n)))
			if len(lines) == 0 {
				continue
			}
			m.Tooltip = lines
			snaps[i].Meta[id] = m
			done[id] = true
		}
	}
}

func tooltipLines(t savedvars.Table) []model.TooltipLine {
	if v, _ := toInt(t["v"]); v != 1 {
		return nil
	}
	list := t.Sub("lines")
	var out []model.TooltipLine
	for j := int64(1); j <= int64(len(list)) && len(out) < model.MaxTooltipLines; j++ {
		ln := list.Sub(j)
		str := func(k string) string { s, _ := ln[k].(string); return s }
		l := model.TooltipLine{Left: str("l"), LeftColor: str("lc"), Right: str("r"), RightColor: str("rc")}
		if l.Left != "" || l.Right != "" {
			out = append(out, l)
		}
	}
	if !model.ValidTooltip(out) {
		return nil
	}
	return out
}

func azSnapshot(s savedvars.Table, opt Options) (model.Snapshot, []string, error) {
	if s == nil {
		return model.Snapshot{}, nil, fmt.Errorf("not a table")
	}
	if v, _ := toInt(s["v"]); v != 1 {
		return model.Snapshot{}, nil, fmt.Errorf("snapshot version %v", s["v"])
	}
	t, ok := toInt(s["t"])
	if !ok || t <= 0 || t > opt.Now.Unix()+600 {
		return model.Snapshot{}, nil, fmt.Errorf("bad scan time %v", s["t"])
	}
	market, _ := s["mk"].(string)
	if market == "" || len(market) > 100 {
		return model.Snapshot{}, nil, fmt.Errorf("missing market")
	}
	fx, _ := s["fx"].(string)
	faction, err := model.ParseFaction(fx)
	if err != nil {
		return model.Snapshot{}, nil, err
	}
	ob, _ := s["ob"].(string)
	observer := HashObserver(opt.Salt, ob)
	snap := model.Snapshot{
		Version: 1, ID: fmt.Sprintf("az-%s-%d", observer, t), Market: market, Faction: faction,
		Time: t, Source: model.SourceAZDAQ, Observer: observer, Items: map[string]model.ItemObs{},
	}
	bad := 0
	for k, v := range s.Sub("items") {
		id, okID := itemKey(k)
		it, okT := v.(savedvars.Table)
		if !okID || !okT {
			bad++
			continue
		}
		min, okP := copper(it["p"])
		qty, okQ := toInt(it["q"])
		if !okP || !okQ || qty <= 0 {
			bad++
			continue
		}
		obs := model.ItemObs{Min: min, Qty: int(qty)}
		d := it.Sub("d")
		for j := int64(1); j <= int64(len(d)); j++ {
			lv := d.Sub(j)
			p, okLP := copper(lv.Get(1))
			q, okLQ := toInt(lv.Get(2))
			if !okLP || !okLQ || q <= 0 || (len(obs.Depth) > 0 && p <= obs.Depth[len(obs.Depth)-1].Price) {
				obs.Depth = nil // malformed depth: keep the item, drop the ladder
				break
			}
			obs.Depth = append(obs.Depth, model.Level{Price: p, Qty: int(q)})
		}
		snap.Items[fmt.Sprint(id)] = obs
		if name, ok := it["nm"].(string); ok && name != "" {
			q, _ := toInt(it["ql"])
			if q < 0 {
				q = 1 // -1 = the client did not know the quality yet; the name is still good
			}
			c, _ := toInt(it["c"])
			sc, _ := toInt(it["sc"])
			if snap.Meta == nil {
				snap.Meta = map[string]model.ItemMeta{}
			}
			snap.Meta[fmt.Sprint(id)] = model.ItemMeta{Name: name, Quality: int(q), Class: int(c), SubClass: int(sc)}
		}
	}
	var warn []string
	if bad > 0 {
		warn = append(warn, fmt.Sprintf("scan at %d: %s with unreadable data skipped", t, plural(bad, "items")))
	}
	if len(snap.Items) == 0 {
		return model.Snapshot{}, warn, fmt.Errorf("no items")
	}
	return snap, warn, nil
}
