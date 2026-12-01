package model

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// ItemMeta is what the game client tells the addon about an item during a scan.
// Names come in the client's language (Chinese on CN clients).
type ItemMeta struct {
	Name     string `json:"name"`
	Quality  int    `json:"q"`
	Class    int    `json:"cls"`
	SubClass int    `json:"sub"`
	// Tooltip is the in-game mouse-over text (stats, requirements, description), when the
	// addon has read it. Sent with one scan per item, not every scan.
	Tooltip []TooltipLine `json:"tt,omitempty"`
}

// TooltipLine is one line of an item tooltip. Colours are "rrggbb"; empty means white.
type TooltipLine struct {
	Left       string `json:"l,omitempty"`
	LeftColor  string `json:"lc,omitempty"`
	Right      string `json:"r,omitempty"`
	RightColor string `json:"rc,omitempty"`
}

// MaxTooltipLines bounds what is stored per item; real item tooltips have about 3 to 15.
const MaxTooltipLines = 30

// ValidTooltip reports whether tooltip lines from a player upload are safe to store and show.
func ValidTooltip(lines []TooltipLine) bool {
	if len(lines) == 0 || len(lines) > MaxTooltipLines || lines[0].Left == "" {
		return false
	}
	text := func(s string) bool {
		return utf8.ValidString(s) && utf8.RuneCountInString(s) <= 200 && !strings.ContainsAny(s, "\x00\n\r")
	}
	color := func(c string) bool {
		if c == "" {
			return true
		}
		if len(c) != 6 {
			return false
		}
		for _, r := range c {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				return false
			}
		}
		return true
	}
	for _, l := range lines {
		if l.Left == "" && l.Right == "" || !text(l.Left) || !text(l.Right) || !color(l.LeftColor) || !color(l.RightColor) {
			return false
		}
	}
	return true
}

// Valid reports whether the metadata is safe to store.
func (m ItemMeta) Valid() bool {
	n := utf8.RuneCountInString(m.Name)
	return n > 0 && n <= 100 && utf8.ValidString(m.Name) && !strings.ContainsAny(m.Name, "\x00\n\r<>") &&
		m.Quality >= 0 && m.Quality <= 8 && m.Class >= 0 && m.Class < 100 && m.SubClass >= 0 && m.SubClass < 100
}

// Item builds the stored item for an ID.
func (m ItemMeta) Item(id int) Item {
	return Item{ID: id, Name: m.Name, Category: CategoryOf(m.Class, m.SubClass), Quality: m.Quality}
}

// PlaceholderItem is shown for items whose name no scan has reported yet.
func PlaceholderItem(id int) Item {
	return Item{ID: id, Name: fmt.Sprintf("物品 #%d", id), Category: "其他", Quality: 1}
}

// CategoryOf maps the game's item class/subclass (Enum.ItemClass) to the site's categories.
// Trade goods are split by material, consumables by kind; everything else by class.
func CategoryOf(class, sub int) string {
	switch class {
	case 0: // Consumable
		switch sub {
		case 1, 2, 3: // potion, elixir, flask
			return "药剂"
		case 5: // food & drink
			return "食物"
		case 6: // item enhancement
			return "附魔"
		}
		return "消耗品"
	case 7: // Trade Goods
		switch sub {
		case 5:
			return "布料"
		case 6:
			return "皮革"
		case 7:
			return "金属"
		case 8:
			return "烹饪"
		case 9:
			return "草药"
		case 10:
			return "元素"
		case 12:
			return "附魔"
		case 1, 2, 3:
			return "工程"
		case 4:
			return "珠宝"
		}
		return "商品"
	case 2:
		return "武器"
	case 4:
		return "护甲"
	case 1, 11:
		return "容器"
	case 3:
		return "宝石"
	case 5:
		return "材料"
	case 6:
		return "弹药"
	case 9:
		return "配方"
	case 12:
		return "任务"
	case 15:
		return "杂项"
	case 17:
		return "战斗宠物"
	}
	return "其他"
}
