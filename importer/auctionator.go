package importer

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/savedvars"
)

// Auctionator stores AUCTIONATOR_PRICE_DATABASE = { __dbversion = 8, [realmKey] = <realm> }.
// <realm> is a CBOR string after a normal logout (C_EncodingUtil.SerializeCBOR), or a plain
// table if the game exited without logging out. Inside, older versions may still have one
// CBOR string per item. Each item:
//
//	{ m = <last min price>, s = <last seen unix time>,
//	  h = { [day] = highest daily min }, l = { [day] = lowest daily min }, a = { [day] = max qty } }
//
// day = floor((time() - SCAN_DAY_0) / 86400) with SCAN_DAY_0 = 2020-01-01 00:00 in the
// player's LOCAL time zone. Auctionator has no per-scan history and no depth, so each day
// becomes one observation: that day's lowest price at local noon.

const auctionatorDBVersion = 8

// auctionatorDay0 returns 2020-01-01 00:00 in a fixed UTC offset.
func auctionatorDay0(tzOffset int64) int64 {
	return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Unix() - tzOffset
}

// realmFaction reads a legacy "Realm Horde" style key; modern keys have no faction.
func realmFaction(realm string) (name string, f model.Faction) {
	for suffix, fac := range map[string]model.Faction{" Alliance": model.Alliance, " Horde": model.Horde, " Neutral": model.Neutral} {
		if strings.HasSuffix(realm, suffix) {
			return strings.TrimSuffix(realm, suffix), fac
		}
	}
	return realm, ""
}

// FromAuctionator converts every realm's daily history into one snapshot per realm per day.
func FromAuctionator(db savedvars.Table, opt Options) ([]model.Snapshot, []string) {
	var warn []string
	if v, _ := toInt(db["__dbversion"]); v != auctionatorDBVersion {
		warn = append(warn, fmt.Sprintf("Auctionator database version %v (expected %d); trying anyway", db["__dbversion"], auctionatorDBVersion))
	}
	realms := make([]string, 0, len(db))
	for k := range db {
		if s, ok := k.(string); ok && s != "__dbversion" {
			realms = append(realms, s)
		}
	}
	sort.Strings(realms)
	day0 := auctionatorDay0(opt.TZOffset)
	var out []model.Snapshot
	for _, realm := range realms {
		data, err := realmTable(db[realm])
		if err != nil {
			warn = append(warn, realm+": skipped: "+err.Error())
			continue
		}
		name, faction := realmFaction(realm)
		if faction == "" {
			faction = opt.AuctionatorFaction
		}
		if faction == "" {
			faction = model.Unknown
			warn = append(warn, realm+": Auctionator does not record the faction; stored as \"?\" (use -au-faction A/H/N if you know it)")
		}
		market := opt.AuctionatorMarket
		if market == "" {
			market = foreverMarket(name, opt.Region)
		}
		if market == "" {
			market = "auctionator:" + trimMarketPart(name)
		}
		observer := HashObserver(opt.Salt, "auctionator:"+realm)

		byDay := map[int64]map[string]model.ItemObs{}
		bad, entries := 0, 0
		for k, v := range data {
			key, _ := k.(string)
			if key != "suffixes" && key != "version" { // Auctionator's own notes, not items
				entries++
			}
			id, ok := auctionatorItemID(key)
			if !ok {
				continue // gear with item level, battle pets, random suffixes: not tracked yet
			}
			it, err := itemTable(v)
			if err != nil {
				bad++
				continue
			}
			for dk, hv := range it.Sub("h") {
				day, ok := dayKey(dk)
				if !ok {
					continue
				}
				low, okL := copper(it.Sub("l").Get(dayStr(day)))
				if !okL {
					low, okL = copper(hv) // l is omitted when it equals h
				}
				if !okL {
					continue
				}
				qty, _ := toInt(it.Sub("a").Get(dayStr(day)))
				if byDay[day] == nil {
					byDay[day] = map[string]model.ItemObs{}
				}
				byDay[day][fmt.Sprint(id)] = model.ItemObs{Min: low, Qty: int(max(qty, 0))}
			}
		}
		if bad > 0 {
			warn = append(warn, fmt.Sprintf("%s: %s with unreadable data skipped", realm, plural(bad, "items")))
		}
		if len(byDay) == 0 && entries > 0 { // nothing in it at all = a realm nobody scanned: nothing to say
			warn = append(warn, realm+": no daily prices found (unrecognised layout?)")
		}
		days := make([]int64, 0, len(byDay))
		for d := range byDay {
			days = append(days, d)
		}
		sort.Slice(days, func(i, j int) bool { return days[i] < days[j] })
		for _, d := range days {
			t := day0 + d*86400 + 12*3600 // local noon
			if now := opt.Now.Unix() - 60; t > now {
				t = now // today: noon has not happened yet
			}
			if t < day0+d*86400 {
				continue
			}
			out = append(out, model.Snapshot{
				Version: 1, ID: fmt.Sprintf("au-%s-%d", observer, d), Market: market, Faction: faction,
				Time: t, Source: model.SourceAuctionator, Observer: observer, Items: byDay[d],
			})
		}
	}
	return out, warn
}

// On Forever, Auctionator keys its database by ruleset ("PvE", "PvP"), not by realm.
// With the region known, those map onto the same markets AZDAQ and DungeonsForever use.
var foreverRulesets = map[string]string{"PvE": "000", "PvP": "100"}

func foreverMarket(name string, region int) string {
	bits, ok := foreverRulesets[name]
	if !ok || region <= 0 {
		return ""
	}
	return fmt.Sprintf("forever:%d:%s", region, bits)
}

// RegionOf returns the region in a "forever:<region>:<rules>" market key, or 0.
func RegionOf(market string) int {
	var r int
	var rest string
	if n, _ := fmt.Sscanf(strings.ReplaceAll(market, ":", " "), "forever %d %s", &r, &rest); n == 2 {
		return r
	}
	return 0
}

func realmTable(v any) (savedvars.Table, error) {
	switch x := v.(type) {
	case savedvars.Table:
		// Newer Auctionator splits a large realm into chunks:
		// { serialized = true, [1] = <CBOR map>, [2] = <CBOR map>, ... }, each chunk a
		// complete CBOR map of some items. Decode every chunk and merge them.
		if x["serialized"] == true {
			merged := savedvars.Table{}
			// A chunk is CBOR text, or a plain table: the game saves the realm it has
			// open that way, and a realm nobody scanned yet as a table with no items.
			for i := int64(1); i <= int64(len(x)); i++ {
				var part savedvars.Table
				switch chunk := x[i].(type) {
				case savedvars.Table:
					part = chunk
				case string:
					var err error
					if part, err = realmTable(chunk); err != nil {
						return nil, fmt.Errorf("chunk %d: %w", i, err)
					}
				default:
					continue
				}
				for k, v := range part {
					merged[k] = v
				}
			}
			return merged, nil
		}
		return x, nil
	case string:
		d, err := savedvars.DecodeCBOR([]byte(x))
		if err != nil {
			return nil, err
		}
		t, ok := d.(savedvars.Table)
		if !ok {
			return nil, fmt.Errorf("realm data is %T, not a table", d)
		}
		return t, nil
	}
	return nil, fmt.Errorf("realm data is %T", v)
}

func itemTable(v any) (savedvars.Table, error) { return realmTable(v) } // same two shapes per item

// auctionatorItemID accepts plain item keys ("12345"). Gear ("g:", "gr:") and pets ("p:")
// need item-level / suffix support in AZDAQ first.
func auctionatorItemID(key string) (int, bool) {
	return itemKey(key)
}

func dayKey(k any) (int64, bool) {
	switch x := k.(type) {
	case int64:
		return x, x > 0
	case string:
		var d int64
		_, err := fmt.Sscanf(x, "%d", &d)
		return d, err == nil && d > 0
	}
	return 0, false
}

func dayStr(d int64) string { return fmt.Sprint(d) }
