package ui

import (
	"encoding/json"

	s "github.com/egoist/mygo/style"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

const prefsSettingKey = model.SettingReaderPrefs

const (
	ThemeModeSystem = "system"
	ThemeModeLight  = "light"
	ThemeModeDark   = "dark"
)

// ReaderTheme defines background, text, muted and accent colors for the reader surface.
type ReaderTheme struct {
	ID    string
	label func() string
	BG    s.Color
	FG    s.Color
	Muted s.Color
	BarBG s.Color
	Dark  bool
}

// DisplayLabel returns the localized theme name.
func (t ReaderTheme) DisplayLabel() string {
	if t.label != nil {
		return t.label()
	}
	return t.ID
}

// ReaderThemes are the built-in day/night reading color palettes.
var ReaderThemes = []ReaderTheme{
	{
		ID:    "paper",
		label: locales.ReaderThemePaper,
		BG:    s.Hex("#f5ecd9"),
		FG:    s.Hex("#3b3226"),
		Muted: s.Hex("#7a6c58"),
		BarBG: s.Hex("#ebe0c9"),
		Dark:  false,
	},
	{
		ID:    "day",
		label: locales.ReaderThemeDay,
		BG:    s.Hex("#ffffff"),
		FG:    s.Hex("#1f2329"),
		Muted: s.Hex("#646a73"),
		BarBG: s.Hex("#f2f3f5"),
		Dark:  false,
	},
	{
		ID:    "green",
		label: locales.ReaderThemeGreen,
		BG:    s.Hex("#dcebd8"),
		FG:    s.Hex("#243322"),
		Muted: s.Hex("#586e56"),
		BarBG: s.Hex("#cde0c8"),
		Dark:  false,
	},
	{
		ID:    "night",
		label: locales.ReaderThemeNight,
		BG:    s.Hex("#16181c"),
		FG:    s.Hex("#b5bac2"),
		Muted: s.Hex("#717782"),
		BarBG: s.Hex("#1f2228"),
		Dark:  true,
	},
	makeCustomTheme(customDayThemeID, s.Hex(defaultCustomDayBG), autoReaderFG(s.Hex(defaultCustomDayBG))),
	makeCustomTheme(customNightThemeID, s.Hex(defaultCustomNightBG), autoReaderFG(s.Hex(defaultCustomNightBG))),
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
	FontSize           float32 `json:"fontSize"`
	LineHeight         float32 `json:"lineHeight"`
	MarginX            float32 `json:"marginX"`
	MarginY            float32 `json:"marginY"`
	ParaGap            float32 `json:"paraGap"`
	ScrollMode         bool    `json:"scrollMode"`
	PageAnim           int     `json:"pageAnim"` // Android pageAnim: 0 cover, 1 slide, 4 none
	ThemeID            string  `json:"themeId"`
	LightTheme         string  `json:"lightTheme"` // remembered non-night theme when toggling night off
	DarkTheme          string  `json:"darkTheme"`  // remembered night theme when toggling night on
	CustomBG           string  `json:"customBg"`
	CustomFG           string  `json:"customFg"`
	CustomFGAuto       bool    `json:"customFgAuto"`
	NightCustomBG      string  `json:"nightCustomBg"`
	NightCustomFG      string  `json:"nightCustomFg"`
	NightCustomFGAuto  bool    `json:"nightCustomFgAuto"`
	ThemeMode          string  `json:"themeMode"`
	DarkUI             bool    `json:"darkUi"`
	ClickActions       [9]int  `json:"clickActions"`
	FontChoice         string  `json:"fontChoice"`
	AppFontChoice      string  `json:"appFontChoice,omitempty"`
	FontBold           bool    `json:"fontBold"`
	LetterSpacing      float32 `json:"letterSpacing"`
	ChineseConverter   int     `json:"chineseConverterType"`
	ThreadCount        int     `json:"threadCount"`
	PreDownloadNum     int     `json:"preDownloadNum"`
	BookshelfLayout    int     `json:"bookshelfLayout"`
	BookshelfSort      int     `json:"bookshelfSort"`
	ActiveBookGroup    int64   `json:"activeBookGroupId"`
	VolumeKeyPage      bool    `json:"volumeKeyPage"`
	DoublePage         string  `json:"doublePage"`    // Android doubleHorizontalPage: "0".."3"
	AutoReadSpeed      int     `json:"autoReadSpeed"` // seconds per page, >= 1
	BgImagePaper       string  `json:"bgImagePaper,omitempty"`
	BgImageDay         string  `json:"bgImageDay,omitempty"`
	BgImageGreen       string  `json:"bgImageGreen,omitempty"`
	BgImageNight       string  `json:"bgImageNight,omitempty"`
	BgImageCustom      string  `json:"bgImageCustom,omitempty"`
	BgImageCustomNight string  `json:"bgImageCustomNight,omitempty"`
	BgAlphaPaper       int     `json:"bgAlphaPaper"` // image opacity 0..100
	BgAlphaDay         int     `json:"bgAlphaDay"`
	BgAlphaGreen       int     `json:"bgAlphaGreen"`
	BgAlphaNight       int     `json:"bgAlphaNight"`
	BgAlphaCustom      int     `json:"bgAlphaCustom"`
	BgAlphaCustomNight int     `json:"bgAlphaCustomNight"`
	AppBgColorLight    string  `json:"appBgColorLight,omitempty"`
	AppBgColorDark     string  `json:"appBgColorDark,omitempty"`
	AppBgImageLight    string  `json:"appBgImageLight,omitempty"`
	AppBgImageDark     string  `json:"appBgImageDark,omitempty"`
	AppBgAlphaLight    int     `json:"appBgAlphaLight"`
	AppBgAlphaDark     int     `json:"appBgAlphaDark"`
	extra              string  // unknown fields kept for forward compatibility
}

func DefaultPrefs() ReaderPrefs {
	return ReaderPrefs{
		FontSize:           19,
		LineHeight:         1.7,
		MarginX:            24,
		MarginY:            20,
		ParaGap:            10,
		ScrollMode:         false,
		ThemeID:            ThemeModeSystem,
		LightTheme:         "paper",
		DarkTheme:          "night",
		CustomBG:           defaultCustomDayBG,
		CustomFGAuto:       true,
		NightCustomBG:      defaultCustomNightBG,
		NightCustomFGAuto:  true,
		ThemeMode:          ThemeModeSystem,
		DarkUI:             false,
		ClickActions:       defaultClickActions(),
		FontChoice:         readerFontDefault,
		FontBold:           false,
		LetterSpacing:      0,
		ThreadCount:        8,
		PreDownloadNum:     1,
		BookshelfLayout:    model.BookshelfLayoutList,
		BookshelfSort:      model.BookshelfSortReadTime,
		ActiveBookGroup:    model.BookGroupAll,
		VolumeKeyPage:      true,
		DoublePage:         "0",
		AutoReadSpeed:      10,
		BgAlphaPaper:       100,
		BgAlphaDay:         100,
		BgAlphaGreen:       100,
		BgAlphaNight:       100,
		BgAlphaCustom:      100,
		BgAlphaCustomNight: 100,
		AppBgAlphaLight:    100,
		AppBgAlphaDark:     100,
	}
}

func (p ReaderPrefs) clamped() ReaderPrefs {
	p.FontSize = min(max(p.FontSize, 14), 32)
	p.LineHeight = min(max(p.LineHeight, 1.3), 2.4)
	p.MarginX = min(max(p.MarginX, 12), 64)
	p.MarginY = min(max(p.MarginY, 12), 48)
	p.ParaGap = min(max(p.ParaGap, 4), 24)
	p.ThreadCount = model.Clamp(p.ThreadCount, model.MinThreads, model.MaxThreads)
	p.PreDownloadNum = model.Clamp(p.PreDownloadNum, model.MinPreDownloadNum, model.MaxPreDownloadNum)
	p.LetterSpacing = min(max(p.LetterSpacing, -1), 4)
	if p.ThemeID == "" {
		p.ThemeID = ThemeModeSystem
	}
	if p.LightTheme == "" || isNightThemeID(p.LightTheme) {
		p.LightTheme = "paper"
	}
	if !isNightThemeID(p.DarkTheme) {
		p.DarkTheme = "night"
	}
	if v := cleanCustomHex(p.CustomBG); v != "" {
		p.CustomBG = v
	} else {
		p.CustomBG = defaultCustomDayBG
	}
	if v := cleanCustomHex(p.NightCustomBG); v != "" {
		p.NightCustomBG = v
	} else {
		p.NightCustomBG = defaultCustomNightBG
	}
	p.CustomFG = cleanCustomHex(p.CustomFG)
	p.NightCustomFG = cleanCustomHex(p.NightCustomFG)
	switch p.ThemeMode {
	case ThemeModeSystem, ThemeModeLight, ThemeModeDark:
	case "":
		if p.DarkUI {
			p.ThemeMode = ThemeModeDark
		} else {
			p.ThemeMode = ThemeModeLight
		}
	default:
		p.ThemeMode = ThemeModeSystem
	}
	if p.FontChoice == "" {
		p.FontChoice = readerFontDefault
	}
	p.ClickActions, _ = normalizeClickActions(p.ClickActions)
	if p.ChineseConverter < 0 || p.ChineseConverter > 2 {
		p.ChineseConverter = 0
	}
	p.BookshelfLayout = model.Clamp(p.BookshelfLayout, model.MinBookshelfLayout, model.MaxBookshelfLayout)
	p.BookshelfSort = model.Clamp(p.BookshelfSort, model.MinBookshelfSort, model.MaxBookshelfSort)
	if p.ActiveBookGroup == 0 {
		p.ActiveBookGroup = model.BookGroupAll
	}
	switch p.DoublePage {
	case "0", "1", "2", "3":
	default:
		p.DoublePage = "0"
	}
	p.AutoReadSpeed = model.Clamp(p.AutoReadSpeed, 1, 600)
	p.BgImagePaper = cleanBgImageName(p.BgImagePaper)
	p.BgImageDay = cleanBgImageName(p.BgImageDay)
	p.BgImageGreen = cleanBgImageName(p.BgImageGreen)
	p.BgImageNight = cleanBgImageName(p.BgImageNight)
	p.BgImageCustom = cleanBgImageName(p.BgImageCustom)
	p.BgImageCustomNight = cleanBgImageName(p.BgImageCustomNight)
	p.BgAlphaPaper = model.Clamp(p.BgAlphaPaper, 0, 100)
	p.BgAlphaDay = model.Clamp(p.BgAlphaDay, 0, 100)
	p.BgAlphaGreen = model.Clamp(p.BgAlphaGreen, 0, 100)
	p.BgAlphaNight = model.Clamp(p.BgAlphaNight, 0, 100)
	p.BgAlphaCustom = model.Clamp(p.BgAlphaCustom, 0, 100)
	p.BgAlphaCustomNight = model.Clamp(p.BgAlphaCustomNight, 0, 100)
	p.PageAnim = p.pageAnimMode()
	p.AppBgColorLight = cleanAppBgColor(p.AppBgColorLight)
	p.AppBgColorDark = cleanAppBgColor(p.AppBgColorDark)
	p.AppBgImageLight = cleanBgImageName(p.AppBgImageLight)
	p.AppBgImageDark = cleanBgImageName(p.AppBgImageDark)
	p.AppBgAlphaLight = model.Clamp(p.AppBgAlphaLight, 0, 100)
	p.AppBgAlphaDark = model.Clamp(p.AppBgAlphaDark, 0, 100)
	return p
}

// EffectiveDark reports whether the app should use its dark appearance.
func (p ReaderPrefs) EffectiveDark(systemDark bool) bool {
	switch p.ThemeMode {
	case ThemeModeDark:
		return true
	case ThemeModeLight:
		return false
	default:
		return systemDark
	}
}

func (p ReaderPrefs) readerThemeByID(id string) ReaderTheme {
	if isCustomThemeID(id) {
		return customThemeFor(p.clamped(), id)
	}
	return LookupReaderTheme(id)
}

func (p ReaderPrefs) lightReaderTheme() ReaderTheme {
	if p.LightTheme != "" && !isNightThemeID(p.LightTheme) {
		return p.readerThemeByID(p.LightTheme)
	}
	return LookupReaderTheme("paper")
}

func (p ReaderPrefs) darkReaderTheme() ReaderTheme {
	if isNightThemeID(p.DarkTheme) {
		return p.readerThemeByID(p.DarkTheme)
	}
	return LookupReaderTheme("night")
}

// EffectiveReaderTheme returns the reading palette. An explicit reader theme
// wins over the app appearance; system follows the OS day/night state.
func (p ReaderPrefs) EffectiveReaderTheme(systemDark bool) ReaderTheme {
	if p.ThemeID != "" && p.ThemeID != ThemeModeSystem {
		return p.readerThemeByID(p.ThemeID)
	}
	if systemDark {
		return p.darkReaderTheme()
	}
	return p.lightReaderTheme()
}

// UnmarshalJSON keeps fields written by newer versions while filling missing
// fields from DefaultPrefs, so old and forward-compatible pref files both work.
func (p *ReaderPrefs) UnmarshalJSON(data []byte) error {
	type plain ReaderPrefs
	next := DefaultPrefs()
	if err := json.Unmarshal(data, (*plain)(&next)); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if _, ok := raw["themeMode"]; !ok {
		if next.DarkUI {
			next.ThemeMode = ThemeModeDark
		} else {
			next.ThemeMode = ThemeModeLight
		}
	}
	knownJSON, err := json.Marshal(plain(next))
	if err != nil {
		return err
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(knownJSON, &known); err != nil {
		return err
	}
	for key := range known {
		delete(raw, key)
	}
	if len(raw) > 0 {
		extraJSON, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		next.extra = string(extraJSON)
	}
	*p = next
	return nil
}

// MarshalJSON writes unknown fields back alongside the fields this version knows.
func (p ReaderPrefs) MarshalJSON() ([]byte, error) {
	type plain ReaderPrefs
	knownJSON, err := json.Marshal(plain(p))
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(knownJSON, &out); err != nil {
		return nil, err
	}
	if p.extra != "" {
		var extra map[string]json.RawMessage
		if err := json.Unmarshal([]byte(p.extra), &extra); err == nil {
			for key, value := range extra {
				if _, exists := out[key]; !exists {
					out[key] = value
				}
			}
		}
	}
	return json.Marshal(out)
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
