package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/savedvars"
)

// Fixtures live in testdata/WTF in the exact folder layout and file format the game uses.
// Regenerate with: AZDAQ_WRITE_FIXTURES=1 go test ./internal/importer -run TestWriteFixtures
const fixtureDir = "testdata/WTF/Account/DEMO/SavedVariables"

var fixtureNow = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) // 17:00 in UTC+8
const scanT = 1796112000                                      // 2026-12-01 08:00 UTC

func opts() Options {
	return Options{Salt: "test-salt", Now: fixtureNow, TZOffset: 8 * 3600}
}

const dfFixture = `
DungeonsForeverProfDB = {
	["schemaVersion"] = 4,
	["prof"] = {
		["auctionScanner"] = {
		},
		["auctionFullScans"] = {
			["rules:1:forever:5:100:Horde"] = {
				["v"] = 4,
				["dv"] = 1,
				["c"] = true,
				["s"] = "client-auction-results",
				["ox"] = true,
				["method"] = "native-replicate-scan",
				["t"] = %[1]d,
				["completedAt"] = %[2]d,
				["mk"] = "rules:1:forever:5:100:Horde",
				["ob"] = "Player-4395-0A1B2C3D",
				["expected"] = 812,
				["received"] = 812,
				["items"] = {
					[14047] = {
						["p"] = 2612.333333333333,
						["q"] = 101,
						["dq"] = 100,
						["d"] = {
							{
								1430, -- [1]
								1, -- [2]
							}, -- [1]
							{
								2600.4, -- [1]
								60, -- [2]
							}, -- [2]
							{
								2600.6, -- [1]
								20, -- [2]
							}, -- [3]
							{
								2700, -- [1]
								20, -- [2]
							}, -- [4]
						},
					},
					[13468] = {
						["p"] = 851234.5,
						["q"] = 3,
						["d"] = {
							{
								851234.5, -- [1]
								2, -- [2]
							}, -- [1]
							{
								900000, -- [1]
								1, -- [2]
							}, -- [2]
						},
					},
					[12359] = {
						["q"] = 0,
						["failure"] = "incomplete",
					},
					[99999] = {
						["p"] = "broken",
						["q"] = 1,
					},
				},
				["ref"] = {
					[7078] = {
						["p"] = 45210,
						["q"] = 22,
					},
				},
			},
			["rules:1:forever:5:100:Alliance"] = {
				["v"] = 4,
				["c"] = true,
				["s"] = "client-auction-results",
				["ox"] = true,
				["t"] = %[3]d,
				["completedAt"] = %[3]d,
				["mk"] = "rules:1:forever:5:100:Alliance",
				["ob"] = "Player-4395-0A1B2C3D",
				["expected"] = 1,
				["received"] = 1,
				["items"] = {
					[14047] = {
						["p"] = 2500,
						["q"] = 50,
						["d"] = {
							{
								2500, -- [1]
								50, -- [2]
							}, -- [1]
						},
					},
				},
			},
			["rules:1:forever:5:100:Horde-old"] = {
				["v"] = 3,
				["t"] = 1,
			},
		},
	},
}
`

// auctionatorFixture builds the file the way Auctionator leaves it after a normal logout
// (realm as one CBOR string) plus a realm left as a plain table after a crash, whose items
// are still CBOR strings from an older version.
func auctionatorFixture() string {
	day := func(d int) string { return fmt.Sprint(d) }
	modern := savedvars.Table{
		"14047": savedvars.Table{"m": int64(2550), "s": int64(scanT),
			"h": savedvars.Table{day(2524): int64(2700), day(2525): int64(2650), day(2526): int64(2600)},
			"l": savedvars.Table{day(2524): int64(2550), day(2526): int64(2500)}, // 2525: l omitted (= h)
			"a": savedvars.Table{day(2524): int64(800), day(2525): int64(760), day(2526): int64(810)}},
		"13468": savedvars.Table{"m": int64(860000), "s": int64(scanT),
			"h": savedvars.Table{day(2526): int64(880000)}, "l": savedvars.Table{day(2526): int64(855000)},
			"a": savedvars.Table{day(2526): int64(4)}},
		"g:19019:80": savedvars.Table{"m": int64(1), "h": savedvars.Table{day(2526): int64(1)}, "l": savedvars.Table{}},
		"p:39":       savedvars.Table{"m": int64(1), "h": savedvars.Table{day(2526): int64(1)}, "l": savedvars.Table{}},
	}
	legacyItem := savedvars.Table{"m": int64(30000), "h": savedvars.Table{day(2525): int64(31000)},
		"l": savedvars.Table{day(2525): int64(29000)}, "a": savedvars.Table{day(2525): int64(12)}}
	var sb strings.Builder
	sb.WriteString("AUCTIONATOR_PRICE_DATABASE = {\n")
	sb.WriteString("\t[\"__dbversion\"] = 8,\n")
	sb.WriteString("\t[\"Nightslayer\"] = " + savedvars.QuoteLua(string(savedvars.EncodeCBOR(modern))) + ",\n")
	sb.WriteString("\t[\"Old Realm Horde\"] = {\n")
	sb.WriteString("\t\t[\"7076\"] = " + savedvars.QuoteLua(string(savedvars.EncodeCBOR(legacyItem))) + ",\n")
	sb.WriteString("\t\t[\"8170\"] = \"not cbor\",\n")
	sb.WriteString("\t},\n")
	sb.WriteString("\t[\"Corrupt\"] = \"\\255\\255\",\n")
	sb.WriteString("}\nAUCTIONATOR_PRICE_DATABASE_GLOBAL = {\n}\n")
	return sb.String()
}

func TestWriteFixtures(t *testing.T) {
	if os.Getenv("AZDAQ_WRITE_FIXTURES") != "1" {
		t.Skip("set AZDAQ_WRITE_FIXTURES=1 to regenerate testdata")
	}
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	df := fmt.Sprintf(dfFixture, scanT, scanT+4, scanT-1800)
	if err := os.WriteFile(filepath.Join(fixtureDir, "DungeonsForeverProf.lua"), []byte(df), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "Auctionator.lua"), []byte(auctionatorFixture()), 0o644); err != nil {
		t.Fatal(err)
	}
	// A per-character file with the same name must be ignored by FindFiles.
	char := "testdata/WTF/Account/DEMO/Realm/Char/SavedVariables"
	if err := os.MkdirAll(char, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(char, "Unrelated.lua"), []byte("X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindFiles(t *testing.T) {
	files, err := FindFiles("testdata/WTF")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 || !strings.HasSuffix(files[0], "AZDAQ.lua") || !strings.HasSuffix(files[1], "Auctionator.lua") || !strings.HasSuffix(files[2], "DungeonsForeverProf.lua") {
		t.Errorf("files = %v", files)
	}
}

func TestDungeonsForever(t *testing.T) {
	res, err := ParseFile(filepath.Join(fixtureDir, "DungeonsForeverProf.lua"), opts())
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != model.SourceDungeonsForever || len(res.Snapshots) != 2 {
		t.Fatalf("source %q, %d snapshots (warnings %v)", res.Source, len(res.Snapshots), res.Warnings)
	}
	var horde model.Snapshot
	for _, s := range res.Snapshots {
		if s.Faction == model.Horde {
			horde = s
		}
	}
	if horde.Market != "forever:5:100" || horde.Time != scanT || horde.Source != "df" {
		t.Errorf("horde snapshot header = %+v", horde)
	}
	if strings.Contains(horde.Observer, "Player") || len(horde.Observer) != 16 || horde.ID != "df-"+horde.Observer+"-1796112000" {
		t.Errorf("observer must be a salted hash, got %q (id %q)", horde.Observer, horde.ID)
	}
	if _, ok := horde.Items["12359"]; ok {
		t.Error("q=0 item should be skipped")
	}
	if _, ok := horde.Items["99999"]; ok {
		t.Error("broken item should be skipped")
	}
	cloth := horde.Items["14047"]
	// fractional prices rounded; 2600.4 and 2600.6 round to 2600 and 2601 (distinct)
	want := []model.Level{{Price: 1430, Qty: 1}, {Price: 2600, Qty: 60}, {Price: 2601, Qty: 20}, {Price: 2700, Qty: 20}}
	if fmt.Sprint(cloth.Depth) != fmt.Sprint(want) || cloth.Min != 1430 || cloth.Ref != 2612 || cloth.Qty != 101 {
		t.Errorf("cloth = %+v", cloth)
	}
	if lotus := horde.Items["13468"]; lotus.Ref != 851235 || lotus.Min != 851235 {
		t.Errorf("lotus = %+v", lotus)
	}
	if fire := horde.Items["7078"]; fire.Ref != 45210 || fire.Depth != nil || fire.Qty != 22 {
		t.Errorf("ref item = %+v", fire)
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "Horde-old: skipped") || !strings.Contains(joined, "1 items with unreadable data") {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

func TestDFMergesRoundedDuplicates(t *testing.T) {
	it := savedvars.Table{"p": 100.0, "q": int64(3), "d": savedvars.Table{
		int64(1): savedvars.Table{int64(1): 99.6, int64(2): int64(1)},
		int64(2): savedvars.Table{int64(1): 100.2, int64(2): int64(2)},
	}}
	obs, ok := dfItem(it)
	if !ok || len(obs.Depth) != 1 || obs.Depth[0] != (model.Level{Price: 100, Qty: 3}) {
		t.Errorf("depth = %+v", obs.Depth)
	}
}

func TestParseDFMarket(t *testing.T) {
	if _, _, err := ParseDFMarket("rules:1:retail:5:100:Horde"); err == nil {
		t.Error("non-forever key accepted")
	}
	if _, _, err := ParseDFMarket("rules:1:forever:5:100:Pandaren"); err == nil {
		t.Error("unknown faction accepted")
	}
}

func TestAuctionator(t *testing.T) {
	o := opts()
	res, err := ParseFile(filepath.Join(fixtureDir, "Auctionator.lua"), o)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]model.Snapshot{}
	for _, s := range res.Snapshots {
		byKey[fmt.Sprintf("%s/%s/%d", s.Market, s.Faction, s.Time)] = s
	}
	// Nightslayer: days 2524, 2525, 2526 → 3 snapshots, faction unknown.
	// Day 2526 = 2026-12-01 in UTC+8; local noon = 04:00 UTC, before fixtureNow.
	noon2526 := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC).Unix()
	today, ok := byKey[fmt.Sprintf("auctionator:Nightslayer/?/%d", noon2526)]
	if !ok {
		t.Fatalf("no snapshot for today's noon; have %v", keys(byKey))
	}
	if len(today.Items) != 2 || !sameObs(today.Items["14047"], model.ItemObs{Min: 2500, Qty: 810}) || today.Items["13468"].Min != 855000 {
		t.Errorf("today = %+v (gear/pet keys must be skipped)", today.Items)
	}
	yesterday := byKey[fmt.Sprintf("auctionator:Nightslayer/?/%d", noon2526-86400)]
	if !sameObs(yesterday.Items["14047"], model.ItemObs{Min: 2650, Qty: 760}) {
		t.Errorf("day with l omitted should use h: %+v", yesterday.Items)
	}
	// Crash-left realm with legacy per-item CBOR; faction from the " Horde" suffix.
	legacy := byKey[fmt.Sprintf("auctionator:Old Realm/H/%d", noon2526-86400)]
	if !sameObs(legacy.Items["7076"], model.ItemObs{Min: 29000, Qty: 12}) {
		t.Errorf("legacy realm = %+v; all keys %v", legacy, keys(byKey))
	}
	if len(res.Snapshots) != 4 {
		t.Errorf("want 4 snapshots, got %d: %v", len(res.Snapshots), keys(byKey))
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, w := range []string{"Corrupt: skipped", "Old Realm Horde: 1 items with unreadable", "Nightslayer: Auctionator does not record the faction"} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing warning %q in %v", w, res.Warnings)
		}
	}

	// With a market and faction supplied, and a clock before today's noon.
	o.AuctionatorMarket, o.AuctionatorFaction = "forever:5:100", model.Horde
	o.Now = time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC) // 09:00 local: noon not reached
	res, _ = ParseFile(filepath.Join(fixtureDir, "Auctionator.lua"), o)
	var todaySnap model.Snapshot
	for _, s := range res.Snapshots {
		if strings.HasSuffix(s.ID, "-2526") {
			todaySnap = s
		}
	}
	if todaySnap.Market != "forever:5:100" || todaySnap.Faction != model.Horde || todaySnap.Time != o.Now.Unix()-60 {
		t.Errorf("override/clamp: %+v", todaySnap)
	}
}

func keys(m map[string]model.Snapshot) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sameObs(a, b model.ItemObs) bool { return fmt.Sprintf("%+v", a) == fmt.Sprintf("%+v", b) }

// testdata/.../AZDAQ.lua is written by the addon's own test suite running the real addon
// code against a mocked WoW API:  lua addon/tests/run.lua <path>
func TestAZDAQAddon(t *testing.T) {
	o := opts()
	o.Now = time.Unix(scanT+7200, 0)
	res, err := ParseFile(filepath.Join(fixtureDir, "AZDAQ.lua"), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != model.SourceAZDAQ || len(res.Snapshots) != 2 || len(res.Warnings) != 0 {
		t.Fatalf("source %q, %d snapshots, warnings %v", res.Source, len(res.Snapshots), res.Warnings)
	}
	horde, neutral := res.Snapshots[0], res.Snapshots[1]
	if horde.Faction != model.Horde || neutral.Faction != model.Neutral || neutral.Time != scanT+3600 {
		t.Errorf("factions/times: %s@%d %s@%d", horde.Faction, horde.Time, neutral.Faction, neutral.Time)
	}
	if horde.Market != "forever:5:100" || horde.Source != "az" || strings.HasPrefix(horde.Observer, "Player") || horde.ID != "az-"+horde.Observer+"-1796112000" {
		t.Errorf("header = %+v", horde)
	}
	cloth := horde.Items["14047"]
	want := []model.Level{{Price: 1430, Qty: 1}, {Price: 2600, Qty: 60}, {Price: 2601, Qty: 20}} // 52020/20 = 2601
	if cloth.Min != 1430 || cloth.Qty != 81 || fmt.Sprint(cloth.Depth) != fmt.Sprint(want) {
		t.Errorf("cloth = %+v", cloth)
	}
	if m := horde.Meta["14047"]; m.Name != "符文布" || m.Class != 7 || m.SubClass != 5 || m.Item(14047).Category != "布料" {
		t.Errorf("cloth meta = %+v", m)
	}
	if m := horde.Meta["7078"]; m.Name != "火焰精华" || m.Item(7078).Category != "元素" {
		t.Errorf("fire meta = %+v", m)
	}
}

func TestAZDAQRejectsUnknownFormat(t *testing.T) {
	snaps, warn := FromAZDAQ(savedvars.Table{"format": int64(2)}, opts())
	if len(snaps) != 0 || len(warn) != 1 || !strings.Contains(warn[0], "not supported") {
		t.Errorf("snaps %v warn %v", snaps, warn)
	}
}

func TestRealWorldShapes(t *testing.T) {
	// DungeonsForever v3 (still found on disk until its next scan) is read like v4.
	v3 := savedvars.Table{"prof": savedvars.Table{"auctionFullScans": savedvars.Table{
		"rules:1:forever:5:100:Alliance": savedvars.Table{"v": int64(3), "c": true, "t": int64(scanT), "mk": "rules:1:forever:5:100:Alliance", "ob": "g",
			"items": savedvars.Table{int64(14047): savedvars.Table{"p": int64(2600), "q": int64(5)}}},
	}}}
	snaps, warn := FromDungeonsForever(v3, opts())
	if len(snaps) != 1 || snaps[0].Faction != model.Alliance || len(warn) != 0 {
		t.Errorf("v3: %v %v", snaps, warn)
	}

	// Auctionator on Forever keys by ruleset; with a region they join the standard markets.
	for name, want := range map[string]string{"PvP": "forever:5:100", "PvE": "forever:5:000", "Nightslayer": ""} {
		if got := foreverMarket(name, 5); got != want {
			t.Errorf("foreverMarket(%q) = %q, want %q", name, got, want)
		}
	}
	if foreverMarket("PvP", 0) != "" {
		t.Error("unknown region must not guess a market")
	}
	if RegionOf("forever:5:100") != 5 || RegionOf("auctionator:x") != 0 || RegionOf("forever:sample:pvp") != 0 {
		t.Error("RegionOf")
	}
	day := fmt.Sprint((scanT - auctionatorDay0(8*3600)) / 86400)
	db := savedvars.Table{"__dbversion": int64(8), "PvP Alliance": savedvars.Table{
		"14047": savedvars.Table{"m": int64(1), "h": savedvars.Table{day: int64(2600)}, "a": savedvars.Table{day: int64(9)}}}}
	o := opts()
	o.Region = 5
	snaps, _ = FromAuctionator(db, o)
	if len(snaps) != 1 || snaps[0].Market != "forever:5:100" || snaps[0].Faction != model.Alliance {
		t.Errorf("PvP Alliance → %+v", snaps)
	}
}

func TestFindFilesSkipsPerCharacterFiles(t *testing.T) {
	root := t.TempDir()
	acct := filepath.Join(root, "Account", "ACC", "SavedVariables")
	char := filepath.Join(root, "Account", "ACC", "95", "Realm-Char", "SavedVariables")
	for _, d := range []string{acct, char, filepath.Join(root, "SavedVariables")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "Auctionator.lua"), []byte("X = 1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := FindFiles(root)
	if err != nil || len(files) != 1 || filepath.Dir(files[0]) != acct {
		t.Errorf("files = %v (%v), want only the account-level file", files, err)
	}
	// Pointing -wtf straight at a SavedVariables folder still works.
	if files, _ := FindFiles(char); len(files) != 1 {
		t.Errorf("direct folder: %v", files)
	}
}

func TestAuctionatorChunkedRealm(t *testing.T) {
	day := fmt.Sprint((scanT - auctionatorDay0(8*3600)) / 86400)
	item := func(price int64) savedvars.Table {
		return savedvars.Table{"m": price, "h": savedvars.Table{day: price}, "a": savedvars.Table{day: int64(3)}}
	}
	chunk1 := savedvars.EncodeCBOR(savedvars.Table{"14047": item(2600), "13468": item(850000)})
	chunk2 := savedvars.EncodeCBOR(savedvars.Table{"7078": item(45000)})
	db := savedvars.Table{"__dbversion": int64(8), "PvP Alliance": savedvars.Table{
		int64(1): string(chunk1), int64(2): string(chunk2), "serialized": true}}
	o := opts()
	o.Region = 5
	snaps, warn := FromAuctionator(db, o)
	if len(snaps) != 1 || len(snaps[0].Items) != 3 || snaps[0].Market != "forever:5:100" || len(warn) != 0 {
		t.Fatalf("chunked realm: %+v warnings %v", snaps, warn)
	}
	// The realm the game has open is saved as a plain table in the chunk's place, and a
	// realm nobody scanned as a table (or CBOR) with only Auctionator's own notes: the
	// first is read like any other, the second is passed over without a warning.
	empty := savedvars.Table{"suffixes": true, "version": int64(2)}
	db = savedvars.Table{"__dbversion": int64(8),
		"PvP Alliance": savedvars.Table{int64(1): savedvars.Table{"14047": item(2600), "7078": item(45000), "suffixes": true, "version": int64(2)},
			"version": int64(2), "serialized": true},
		"PvE Alliance": savedvars.Table{int64(1): empty, "version": int64(2), "serialized": true},
		"PvE Horde":    savedvars.Table{int64(1): string(savedvars.EncodeCBOR(empty)), "serialized": true}}
	snaps, warn = FromAuctionator(db, o)
	if len(snaps) != 1 || len(snaps[0].Items) != 2 || snaps[0].Faction != model.Alliance || snaps[0].Market != "forever:5:100" || len(warn) != 0 {
		t.Fatalf("open and empty realms: %+v warnings %v", snaps, warn)
	}
	// An unrecognised layout must warn instead of silently producing nothing.
	_, warn = FromAuctionator(savedvars.Table{"__dbversion": int64(8), "PvE": savedvars.Table{"weird": int64(1)}}, o)
	if !strings.Contains(strings.Join(warn, " "), "no daily prices found") {
		t.Errorf("warnings = %v", warn)
	}
}

func TestAZDAQUnknownQualityKeepsName(t *testing.T) {
	db := savedvars.Table{"format": int64(1), "snapshots": savedvars.Table{int64(1): savedvars.Table{
		"v": int64(1), "t": int64(scanT), "mk": "forever:5:100", "fx": "A", "ob": "g",
		"items": savedvars.Table{int64(14047): savedvars.Table{"p": int64(2600), "q": int64(5), "nm": "符文布", "ql": int64(-1), "c": int64(7), "sc": int64(5)}},
	}}}
	snaps, _ := FromAZDAQ(db, opts())
	m := snaps[0].Meta["14047"]
	if !m.Valid() || m.Name != "符文布" || m.Quality != 1 {
		t.Errorf("meta = %+v valid=%v", m, m.Valid())
	}
}

func TestAZDAQTooltipsGoOnTheNewestScan(t *testing.T) {
	src := `AZDAQ_DB = { ["format"]=1,
		["tooltips"]={
			[13468]={ ["v"]=1, ["t"]=1, ["lines"]={ { ["l"]="黑莲花", ["lc"]="1eff00" }, { ["l"]="需要 草药学 (300)" }, { ["l"]="装备：+10 耐力", ["lc"]="00ff00", ["r"]="双手" } } },
			[14047]={ ["v"]=1, ["t"]=1, ["lines"]={ { ["l"]="符文布" } } },
			[2589]={ ["v"]=1, ["t"]=1, ["lines"]={ { ["l"]="bad\ncolour", ["lc"]="RED" } } },
		},
		["snapshots"]={
			{ ["v"]=1, ["t"]=1796112000, ["mk"]="forever:5:100", ["fx"]="A", ["ob"]="p",
			  ["items"]={ [13468]={ ["p"]=1, ["q"]=1, ["nm"]="黑莲花", ["ql"]=2 }, [14047]={ ["p"]=1, ["q"]=1, ["nm"]="符文布", ["ql"]=1 } } },
			{ ["v"]=1, ["t"]=1796115600, ["mk"]="forever:5:100", ["fx"]="A", ["ob"]="p",
			  ["items"]={ [13468]={ ["p"]=2, ["q"]=1, ["nm"]="黑莲花", ["ql"]=2 }, [2589]={ ["p"]=1, ["q"]=1, ["nm"]="亚麻布", ["ql"]=1 } } },
		} }`
	o := opts()
	o.Now = time.Unix(1796120000, 0)
	res, err := ParseSource("AZDAQ.lua", []byte(src), o)
	if err != nil || len(res.Snapshots) != 2 {
		t.Fatalf("%v %d", err, len(res.Snapshots))
	}
	old, newest := res.Snapshots[0], res.Snapshots[1]
	lotus := newest.Meta["13468"].Tooltip
	if len(lotus) != 3 || lotus[0].LeftColor != "1eff00" || lotus[2].Right != "双手" {
		t.Errorf("lotus tooltip on the newest scan: %+v", lotus)
	}
	if len(old.Meta["13468"].Tooltip) != 0 {
		t.Error("tooltip sent twice")
	}
	if len(old.Meta["14047"].Tooltip) != 1 {
		t.Error("an item only in an older scan gets its tooltip there")
	}
	if len(newest.Meta["2589"].Tooltip) != 0 {
		t.Error("invalid tooltip (newline, bad colour) must be dropped")
	}
}
