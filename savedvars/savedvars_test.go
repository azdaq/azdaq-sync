package savedvars

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

// A file in the shape WoW writes: tabs, trailing commas, "-- [n]" comments, [n] keys.
const wowFile = `
DungeonsForeverProfDB = {
	["prof"] = {
		["auctionFullScans"] = {
			["rules:1:forever:5:100:Horde"] = {
				["v"] = 4,
				["t"] = 1796112000,
				["c"] = true,
				["items"] = {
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
				},
			},
		},
	},
	["name"] = "a \"quoted\" name\\path\n",
	["neg"] = -12,
	["exp"] = 1.5e3,
	["hex"] = 0x1F,
	["off"] = false,
	["gone"] = nil,
}
OtherVar = nil
Third = "x"
`

func TestParseFile(t *testing.T) {
	vars, err := ParseFile([]byte(wowFile))
	if err != nil {
		t.Fatal(err)
	}
	if vars["Third"] != "x" || vars["OtherVar"] != nil {
		t.Errorf("top-level vars = %v", vars)
	}
	db := vars["DungeonsForeverProfDB"].(Table)
	if db["name"] != "a \"quoted\" name\\path\n" || db["neg"] != int64(-12) || db["exp"] != 1500.0 ||
		db["hex"] != int64(31) || db["off"] != false {
		t.Errorf("scalars: %#v", db)
	}
	if _, ok := db["gone"]; ok {
		t.Error("nil values should not be stored")
	}
	batch := db.Sub("prof").Sub("auctionFullScans").Sub("rules:1:forever:5:100:Horde")
	item := batch.Sub("items").Sub(13468)
	if item == nil || item["p"] != 851234.5 || item["q"] != int64(3) {
		t.Fatalf("item = %#v", item)
	}
	lvl := item.Sub("d").Sub(1)
	if lvl.Get(1) != 851234.5 || lvl.Get(2) != int64(2) {
		t.Errorf("depth level = %#v", lvl)
	}
}

func TestParseRejectsCode(t *testing.T) {
	for _, src := range []string{
		`X = os.execute("rm -rf /")`,
		`X = function() end`,
		`X = { 1, 2`,
		`X = "unterminated`,
		`X = "bad \q escape"`,
		`X = ` + strings.Repeat("{", 500) + strings.Repeat("}", 500),
	} {
		if _, err := ParseFile([]byte(src)); err == nil {
			t.Errorf("accepted %q", src[:min(len(src), 40)])
		}
	}
}

func TestStringEscapes(t *testing.T) {
	vars, err := ParseFile([]byte(`A = "\0\1\255\x41\65\0659\a\z   end" B = [[long
string]] C = '\''`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := vars["A"], "\x00\x01\xffAAA9\aend"; got != want {
		t.Errorf("A = %q, want %q", got, want)
	}
	if vars["B"] != "long\nstring" || vars["C"] != "'" {
		t.Errorf("B = %q C = %q", vars["B"], vars["C"])
	}
}

func TestCBORRoundTripThroughLuaString(t *testing.T) {
	// What Auctionator writes: a realm table serialized to CBOR, stored as a Lua string.
	realm := Table{
		"13468":   Table{"m": int64(851234), "s": int64(1796112000), "h": Table{"2161": int64(900000)}, "l": Table{"2161": int64(840000)}, "a": Table{"2161": int64(3)}},
		"g:1:200": Table{"m": int64(5), "h": Table{"2161": int64(5)}, "l": Table{}},
		"neg":     int64(-70000),
		"f":       2.5,
		"big":     int64(1) << 40,
		"bin":     "\x00\x01\xff9",
	}
	blob := EncodeCBOR(realm)
	vars, err := ParseFile([]byte("AUCTIONATOR_PRICE_DATABASE = {\n\t[\"Realm\"] = " + QuoteLua(string(blob)) + ",\n}"))
	if err != nil {
		t.Fatal(err)
	}
	raw := vars["AUCTIONATOR_PRICE_DATABASE"].(Table)["Realm"].(string)
	if raw != string(blob) {
		t.Fatalf("blob did not survive Lua quoting: %d vs %d bytes", len(raw), len(blob))
	}
	got, err := DecodeCBOR([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, realm) {
		t.Errorf("round trip:\n got %#v\nwant %#v", got, realm)
	}
}

func TestCBORDecodeEdgeCases(t *testing.T) {
	cases := map[string]any{
		"\x83\x01\x02\x03":                              Table{int64(1): int64(1), int64(2): int64(2), int64(3): int64(3)}, // array → 1-based
		"\xf9\x3c\x00":                                  1.0,                                                               // half float
		"\xfa\x3f\xc0\x00\x00":                          1.5,                                                               // single float
		"\x7f\x61a\x62bc\xff":                           "abc",                                                             // indefinite text
		"\xbf\x61k\x01\xff":                             Table{"k": int64(1)},                                              // indefinite map
		"\xc1\x1a\x00\x01\x00\x00":                      int64(65536),                                                      // tagged value
		"\xa1\xfb\x40\x08\x00\x00\x00\x00\x00\x00\x61x": Table{int64(3): "x"},                                              // float key 3.0 → 3
	}
	for in, want := range cases {
		got, err := DecodeCBOR([]byte(in))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%x: got %#v (%v), want %#v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "\x18", "\x62a", "\x01\x02", "\x1c"} {
		if _, err := DecodeCBOR([]byte(bad)); err == nil {
			t.Errorf("%x: accepted invalid CBOR", bad)
		}
	}
	if v, _ := DecodeCBOR([]byte("\xf9\x7c\x00")); !math.IsInf(v.(float64), 1) {
		t.Errorf("half +inf = %v", v)
	}
}
