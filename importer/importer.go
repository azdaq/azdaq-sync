// Package importer turns addon SavedVariables (DungeonsForever, Auctionator) into
// AZDAQ snapshots ready for POST /api/upload.
package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/savedvars"
)

// Options control the conversion.
type Options struct {
	// Salt mixes into observer hashes so raw character GUIDs never leave the computer.
	Salt string
	// Now is used to reject scans from the future; defaults to time.Now.
	Now time.Time
	// AuctionatorMarket overrides the market key for Auctionator data, which only knows the realm name.
	AuctionatorMarket string
	// AuctionatorFaction is used when an Auctionator realm key has no faction suffix ("?" if empty).
	AuctionatorFaction model.Faction
	// TZOffset is the player's UTC offset in seconds; Auctionator counts days in local time.
	TZOffset int64
	// Region (GetCurrentRegion, 5 = China) lets Auctionator's Forever keys ("PvP Alliance",
	// "PvE") join the same markets as AZDAQ and DungeonsForever data. 0 = unknown.
	Region int
}

// Result is what one file produced.
type Result struct {
	File      string
	Source    model.Source
	Snapshots []model.Snapshot
	Warnings  []string
}

// FindFiles returns the supported SavedVariables files under path, which may be the WTF
// folder, an account folder, a SavedVariables folder or a single file.
func FindFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	var out []string
	err = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		// Only account-wide files: WTF/Account/<account>/SavedVariables/<file>. Per-character
		// files with the same names (…/<realm>/<character>/SavedVariables/) hold settings only.
		dir := filepath.Dir(p)
		if filepath.Base(dir) != "SavedVariables" || (filepath.Base(filepath.Dir(filepath.Dir(dir))) != "Account" && !isRoot(path, dir)) {
			return nil
		}
		switch d.Name() {
		case "AZDAQ.lua", "Auctionator.lua", "DungeonsForeverProf.lua":
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// isRoot lets -wtf point straight at a SavedVariables folder.
func isRoot(root, dir string) bool {
	a, err1 := filepath.Abs(root)
	b, err2 := filepath.Abs(dir)
	return err1 == nil && err2 == nil && a == b
}

// ParseFile reads one SavedVariables file and converts whatever it recognises.
func ParseFile(path string, opt Options) (Result, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return Result{File: path}, err
	}
	return ParseSource(path, src, opt)
}

// ParseSource is ParseFile for contents already in memory (e.g. a file uploaded on the
// website). name is only used in messages.
func ParseSource(name string, src []byte, opt Options) (Result, error) {
	path := name
	res := Result{File: name}
	vars, err := savedvars.ParseFile(src)
	if err != nil {
		return res, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	if t, ok := vars["AZDAQ_DB"].(savedvars.Table); ok {
		res.Source = model.SourceAZDAQ
		res.Snapshots, res.Warnings = FromAZDAQ(t, opt)
		return res, nil
	}
	if t, ok := vars["DungeonsForeverProfDB"].(savedvars.Table); ok {
		res.Source = model.SourceDungeonsForever
		res.Snapshots, res.Warnings = FromDungeonsForever(t, opt)
		return res, nil
	}
	if t, ok := vars["AUCTIONATOR_PRICE_DATABASE"].(savedvars.Table); ok {
		res.Source = model.SourceAuctionator
		res.Snapshots, res.Warnings = FromAuctionator(t, opt)
		return res, nil
	}
	return res, fmt.Errorf("%s: no AZDAQ_DB, DungeonsForeverProfDB or AUCTIONATOR_PRICE_DATABASE found", filepath.Base(path))
}

// HashObserver turns a character GUID (or any identifier) into a short, salted, one-way ID.
func HashObserver(salt, raw string) string {
	sum := sha256.Sum256([]byte(salt + "\x00" + raw))
	return hex.EncodeToString(sum[:8])
}

/* ---------- small helpers for loosely typed Lua values ---------- */

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	}
	return 0, false
}

func toInt(v any) (int64, bool) {
	f, ok := toFloat(v)
	if !ok || f != math.Trunc(f) {
		return 0, false
	}
	return int64(f), true
}

// copper rounds a (possibly fractional) per-unit price to whole copper.
func copper(v any) (model.Copper, bool) {
	f, ok := toFloat(v)
	if !ok || f <= 0 || f > 1e13 {
		return 0, false
	}
	c := model.Copper(math.Round(f))
	return max(c, 1), true
}

func itemKey(k any) (int, bool) {
	switch x := k.(type) {
	case int64:
		return int(x), x > 0 && x < 1<<31
	case string:
		var id int
		_, err := fmt.Sscanf(x, "%d", &id)
		return id, err == nil && fmt.Sprint(id) == x && id > 0
	}
	return 0, false
}

func plural(n int, what string) string { return fmt.Sprintf("%d %s", n, what) }

func trimMarketPart(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, ":", "_")) }

// ParseFiles parses several SavedVariables files and returns all their snapshots.
// Auctionator files go last: AZDAQ and DungeonsForever data tell us which region its
// realm keys belong to. each (optional) is called once per file with its result or error.
func ParseFiles(files []string, opt Options, each func(file string, res Result, err error)) []model.Snapshot {
	files = append([]string(nil), files...)
	sort.SliceStable(files, func(i, j int) bool {
		return filepath.Base(files[i]) != "Auctionator.lua" && filepath.Base(files[j]) == "Auctionator.lua"
	})
	var all []model.Snapshot
	for _, f := range files {
		if opt.Region == 0 && filepath.Base(f) == "Auctionator.lua" {
			for _, s := range all {
				if r := RegionOf(s.Market); r > 0 {
					opt.Region = r
					break
				}
			}
		}
		res, err := ParseFile(f, opt)
		if each != nil {
			each(f, res, err)
		}
		if err == nil {
			all = append(all, res.Snapshots...)
		}
	}
	return all
}
