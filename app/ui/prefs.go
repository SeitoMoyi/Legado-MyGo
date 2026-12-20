package ui

import (
	"encoding/json"

	s "github.com/egoist/mygo/style"

	"legado-mygo/core/store"
)

const prefsSettingKey = "reader_prefs_v1"

// ReaderTheme defines background, text, muted and accent colors for the reader surface.
type ReaderTheme struct {
	ID    string
	Label string
	BG    s.Color
	FG    s.Color
	Muted s.Color
	BarBG s.Color
	Dark  bool
}

// ReaderThemes are the built-in day/night reading color palettes.
var ReaderThemes = []ReaderTheme{
	{
		ID:    "paper",
		Label: "米纸",
		BG:    s.Hex("#f5ecd9"),
		FG:    s.Hex("#3b3226"),
		Muted: s.Hex("#7a6c58"),
		BarBG: s.Hex("#ebe0c9"),
		Dark:  false,
	},
	{
		ID:    "day",
		Label: "日间",
		BG:    s.Hex("#ffffff"),
		FG:    s.Hex("#1f2329"),
		Muted: s.Hex("#646a73"),
		BarBG: s.Hex("#f2f3f5"),
		Dark:  false,
	},
	{
		ID:    "green",
		Label: "护眼",
		BG:    s.Hex("#dcebd8"),
		FG:    s.Hex("#243322"),
		Muted: s.Hex("#586e56"),
		BarBG: s.Hex("#cde0c8"),
		Dark:  false,
	},
	{
		ID:    "night",
		Label: "夜间",
		BG:    s.Hex("#16181c"),
		FG:    s.Hex("#b5bac2"),
		Muted: s.Hex("#717782"),
		BarBG: s.Hex("#1f2228"),
		Dark:  true,
	},
}

// LookupReaderTheme returns the ReaderTheme matching id, defaulting to "paper".
func LookupReaderTheme(id string) ReaderTheme {
	for _, t := range ReaderThemes {
		if t.ID == id {
			return t
		}
	}
	return ReaderThemes[0]
}

// ReaderPrefs stores persisted reader, prefetch, and download preferences.
type ReaderPrefs struct {
	FontSize       float32 `json:"fontSize"`
	LineHeight     float32 `json:"lineHeight"`
	MarginX        float32 `json:"marginX"`
	MarginY        float32 `json:"marginY"`
	ParaGap        float32 `json:"paraGap"`
	ScrollMode     bool    `json:"scrollMode"`
	ThemeID        string  `json:"themeId"`
	LightTheme     string  `json:"lightTheme"` // remembered non-night theme when toggling night off
	DarkUI         bool    `json:"darkUi"`
	ThreadCount    int     `json:"threadCount"`
	PreDownloadNum int     `json:"preDownloadNum"`
}

func DefaultPrefs() ReaderPrefs {
	return ReaderPrefs{
		FontSize:       19,
		LineHeight:     1.7,
		MarginX:        24,
		MarginY:        20,
		ParaGap:        10,
		ScrollMode:     false,
		ThemeID:        "paper",
		LightTheme:     "paper",
		DarkUI:         false,
		ThreadCount:    8,
		PreDownloadNum: 1,
	}
}

func (p ReaderPrefs) clamped() ReaderPrefs {
	if p.FontSize < 14 {
		p.FontSize = 14
	}
	if p.FontSize > 32 {
		p.FontSize = 32
	}
	if p.LineHeight < 1.3 {
		p.LineHeight = 1.3
	}
	if p.LineHeight > 2.4 {
		p.LineHeight = 2.4
	}
	if p.MarginX < 12 {
		p.MarginX = 12
	}
	if p.MarginX > 64 {
		p.MarginX = 64
	}
	if p.MarginY < 12 {
		p.MarginY = 12
	}
	if p.MarginY > 48 {
		p.MarginY = 48
	}
	if p.ParaGap < 4 {
		p.ParaGap = 4
	}
	if p.ParaGap > 24 {
		p.ParaGap = 24
	}
	if p.ThreadCount < 1 {
		p.ThreadCount = 1
	}
	if p.ThreadCount > 16 {
		p.ThreadCount = 16
	}
	if p.PreDownloadNum < 0 {
		p.PreDownloadNum = 0
	}
	if p.PreDownloadNum > 20 {
		p.PreDownloadNum = 20
	}
	if p.ThemeID == "" {
		p.ThemeID = "paper"
	}
	if p.LightTheme == "" || p.LightTheme == "night" {
		p.LightTheme = "paper"
	}
	return p
}

func loadPrefs(db *store.Store) ReaderPrefs {
	if db == nil {
		return DefaultPrefs()
	}
	raw, ok, err := db.Setting(prefsSettingKey)
	if err != nil || !ok || raw == "" {
		return DefaultPrefs()
	}
	p := DefaultPrefs()
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return DefaultPrefs()
	}
	return p.clamped()
}

func savePrefs(db *store.Store, p ReaderPrefs) {
	if db == nil {
		return
	}
	if b, err := json.Marshal(p.clamped()); err == nil {
		_ = db.SetSetting(prefsSettingKey, string(b))
	}
}
