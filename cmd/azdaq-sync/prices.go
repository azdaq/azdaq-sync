package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/azdaq/azdaq-sync/savedvars"
)

// Price history for the addon. The game cannot go online, so this program downloads the
// last 7 days of prices from the website and writes them into the addon's own folder as
// Data.lua; the addon shows them on mouse-over (current price, 24-hour change, trend).
// The game reads the file at login and on /reload.
//
// Nothing the server sends is written as it is: the file is built here from item numbers
// and price fields that passed the checks below, so a wrong or hostile answer cannot put
// code into the game.

const (
	dataFile       = "Data.lua"
	pricesMaxBody  = 16 << 20
	pricesMaxItems = 200000
	pricesMarkets  = 3 // markets written at most (a player's realms)
)

// priceEntry is the only shape an item line may have: "min,ref,qty,prev|d1,...,d7",
// digits only. Market.lua (A.ParseEntry) reads exactly this.
var priceEntry = regexp.MustCompile(`^\d{0,12},\d{0,12},\d{0,9},\d{0,12}\|\d{0,12}(,\d{0,12}){6}$`)

var factions = []string{"A", "H", "N"}

// priceSet is one auction house's prices.
type priceSet struct {
	Market  string
	Faction string
	Time    int64
	Items   map[int]string
}

type pricesView struct {
	On      bool  `json:"on"`      // the player has not switched it off
	Ready   bool  `json:"ready"`   // an addon that reads Data.lua is installed
	At      int64 `json:"at"`      // when Data.lua was last written (0 = not in this run)
	Items   int   `json:"items"`   // items in it
	Markets int   `json:"markets"` // markets in it
}

// playedMarkets reads from the addon's saved files which markets this player is in: the
// one the addon noted at login (AZDAQ_DB.me.mk) first, then those of the saved scans.
func playedMarkets(files []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(v any) {
		s, _ := v.(string)
		if s != "" && len(s) <= 80 && !seen[s] && len(out) < pricesMarkets {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, f := range files {
		if !strings.EqualFold(filepath.Base(f), "AZDAQ.lua") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		vars, err := savedvars.ParseFile(src)
		if err != nil {
			continue
		}
		db, _ := vars["AZDAQ_DB"].(savedvars.Table)
		if db == nil {
			continue
		}
		if me := db.Sub("me"); me != nil {
			add(me.Get("mk"))
		}
		snaps := db.Sub("snapshots")
		for i := len(snaps); i >= 1; i-- { // newest first
			if s := snaps.Sub(i); s != nil {
				add(s.Get("mk"))
			}
		}
	}
	return out
}

// fetchPrices downloads one auction house's prices and keeps only well-formed entries.
// A set without items is returned as nil: that auction house has no data.
func fetchPrices(ctx context.Context, server, market, faction string) (*priceSet, error) {
	u := strings.TrimRight(server, "/") + "/api/addon-data?market=" + url.QueryEscape(market) + "&faction=" + faction
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "azdaq-sync/"+appVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, errors.New("连不上服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("服务器返回了 %d", resp.StatusCode)
	}
	var in struct {
		V     int               `json:"v"`
		T     int64             `json:"t"`
		Days  int               `json:"days"`
		Items map[string]string `json:"items"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, pricesMaxBody+1))
	if err != nil || len(body) > pricesMaxBody {
		return nil, errors.New("服务器的回答太大或中断了")
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, errors.New("服务器的回答看不懂")
	}
	if in.V != 1 || in.Days != 7 || in.T <= 0 || len(in.Items) > pricesMaxItems {
		return nil, errors.New("服务器的回答是这个版本不认识的格式")
	}
	set := &priceSet{Market: market, Faction: faction, Time: in.T, Items: make(map[int]string, len(in.Items))}
	for k, v := range in.Items {
		id, err := strconv.Atoi(k)
		if err != nil || id <= 0 || id > 1<<30 || !priceEntry.MatchString(v) {
			continue // not an item line: left out
		}
		set.Items[id] = v
	}
	if len(set.Items) == 0 {
		return nil, nil
	}
	return set, nil
}

// renderDataLua writes the sets as the addon's Data.lua. The output depends only on the
// sets (sorted), so the same data always gives the same file.
func renderDataLua(sets []*priceSet) []byte {
	sort.Slice(sets, func(i, j int) bool {
		if sets[i].Market != sets[j].Market {
			return sets[i].Market < sets[j].Market
		}
		return sets[i].Faction < sets[j].Faction
	})
	var b bytes.Buffer
	b.WriteString("-- Price history from the AZDAQ website, written by azdaq-sync. Do not edit:\n")
	b.WriteString("-- it is replaced regularly. See Market.lua for the format.\n")
	b.WriteString("AZDAQ_DATA = { v = 1, markets = {\n")
	for i := 0; i < len(sets); {
		market := sets[i].Market
		b.WriteString("[" + savedvars.QuoteLua(market) + "] = {\n")
		for ; i < len(sets) && sets[i].Market == market; i++ {
			s := sets[i]
			ids := make([]int, 0, len(s.Items))
			for id := range s.Items {
				ids = append(ids, id)
			}
			sort.Ints(ids)
			fmt.Fprintf(&b, "%s = { t = %d, n = %d, items = {\n", s.Faction, s.Time, len(ids))
			for _, id := range ids {
				fmt.Fprintf(&b, "[%d]=\"%s\",\n", id, s.Items[id]) // digits, commas and one bar only (priceEntry)
			}
			b.WriteString("} },\n")
		}
		b.WriteString("},\n")
	}
	b.WriteString("} }\n")
	return b.Bytes()
}

// writeDataLua replaces <AddOns>/AZDAQ/Data.lua. It writes next to the file and renames,
// so the game never reads half a file. Only an addon that already has a Data.lua gets
// one: older addon versions do not load it.
func writeDataLua(addons string, content []byte) error {
	target := filepath.Join(addons, addonName, dataFile)
	if !exists(target) {
		return errNoDataFile
	}
	tmp := target + ".azdaq-new"
	if err := os.WriteFile(tmp, content, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

var errNoDataFile = errors.New("the installed addon has no Data.lua")

// refreshPrices downloads the prices for the player's markets and writes Data.lua.
// It returns how many items were written; 0 with a nil error means there was nothing to
// do (switched off, no addon, market not known yet, or no data on the site).
func (e *Engine) refreshPrices(ctx context.Context) (int, error) {
	e.mu.Lock()
	cfg, files := e.cfg, append([]string(nil), e.files...)
	e.mu.Unlock()
	if cfg.NoPrices || cfg.Terms < termsVersion {
		return 0, nil
	}
	st := e.addonState()
	if st.Folder == "" || !exists(filepath.Join(st.Folder, addonName, dataFile)) {
		return 0, nil
	}
	markets := playedMarkets(files)
	if len(markets) == 0 {
		return 0, nil
	}
	var sets []*priceSet
	items := 0
	for _, mk := range markets {
		for _, f := range factions {
			set, err := fetchPrices(ctx, cfg.Server, mk, f)
			if err != nil {
				return 0, err
			}
			if set != nil {
				sets = append(sets, set)
				items += len(set.Items)
			}
		}
	}
	if len(sets) == 0 {
		return 0, nil
	}
	if err := writeDataLua(st.Folder, renderDataLua(sets)); err != nil {
		if errors.Is(err, errNoDataFile) {
			return 0, nil
		}
		return 0, writeProblem(err)
	}
	e.mu.Lock()
	first := e.prices.At == 0
	e.prices.At, e.prices.Items, e.prices.Markets = time.Now().Unix(), items, len(markets)
	e.mu.Unlock()
	if first {
		e.logf("ok", "已把最近 7 天的价格写进插件（%d 件物品）。游戏里 /reload 后鼠标提示会显示。", items)
	}
	return items, nil
}

func (e *Engine) pricesState() pricesView {
	e.mu.Lock()
	v := e.prices
	v.On = !e.cfg.NoPrices
	e.mu.Unlock()
	st := e.addonState()
	v.Ready = st.Folder != "" && exists(filepath.Join(st.Folder, addonName, dataFile))
	return v
}
