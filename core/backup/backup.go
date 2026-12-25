// Package backup implements Android Legado-compatible ZIP backup/restore,
// passthrough preservation, config.xml mapping, BackupAES decryption, snapshots,
// WebDAV transport, and reading progress synchronization.
package backup

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

const (
	// WebDAVPasswordSecretKey is the host.Secrets key holding the WebDAV password.
	WebDAVPasswordSecretKey = "webdav_password"

	maxTotalUncompressed = 128 * 1024 * 1024
	maxSingleEntryBytes  = 32 * 1024 * 1024

	// DefaultMaxSnapshots is how many pre-restore snapshots to keep by default.
	DefaultMaxSnapshots = 5

	// Setting keys used for preserving unmodified out-of-range Android values.
	// SettingSourceSort and SettingReadRecordSort hold the list orders.
	SettingSourceSort     = "book_source_sort_v1"
	SettingReadRecordSort = "readRecordSort"
)

var clickActionKeys = [9]string{
	"clickActionTopLeft",
	"clickActionTopCenter",
	"clickActionTopRight",
	"clickActionMiddleLeft",
	"clickActionMiddleCenter",
	"clickActionMiddleRight",
	"clickActionBottomLeft",
	"clickActionBottomCenter",
	"clickActionBottomRight",
}

// Known parsed entity files (stored in dedicated SQLite tables).
var knownEntityFiles = map[string]bool{
	"bookshelf.json":     true,
	"bookSource.json":    true,
	"replaceRule.json":   true,
	"bookmark.json":      true,
	"readRecord.json":    true,
	"searchHistory.json": true,
	"dictRule.json":      true,
	"txtTocRule.json":    true,
	"sourceSub.json":     true,
	"bookGroup.json":     true,
	"config.xml":         true,
}

// IgnoreOptions controls which categories are skipped during Restore.
type IgnoreOptions struct {
	ReadingConfig   bool `json:"readingConfig"`
	ThemeMode       bool `json:"themeMode"`
	ThemeConfig     bool `json:"themeConfig"`
	CoverConfig     bool `json:"coverConfig"`
	ThreadCount     bool `json:"threadCount"`
	LocalBooks      bool `json:"localBooks"`
	BookshelfLayout bool `json:"bookshelfLayout"`
}

// Summary reports how many items a parsed backup contains.
type Summary struct {
	Books        int
	Sources      int
	ReplaceRules int
	Bookmarks    int
	ReadRecords  int
	Keywords     int
	DictRules    int
	TxtTocRules  int
	RuleSubs     int
	BookGroups   int
	Passthrough  int
	HasConfig    bool
}

// BookGroupRecord preserves unknown JSON fields of a bookGroup.json entry.
type BookGroupRecord struct {
	model.BookGroup
	Raw map[string]any
}

// Backup is a validated, in-memory representation of a Legado backup ZIP.
type Backup struct {
	Books        []*model.Book
	Sources      []*model.BookSource
	ReplaceRules []*model.ReplaceRule
	Bookmarks    []*model.Bookmark
	ReadRecords  []store.ReadRecordRow
	Keywords     []store.SearchKeyword
	DictRules    []*model.DictRule
	TxtTocRules  []*model.TxtTocRule
	RuleSubs     []*model.RuleSub
	BookGroups   []BookGroupRecord
	Config       *configMap
	ConfigRaw    []byte
	Passthrough  map[string][]byte
}

// Summary returns item counts for the confirmation preview dialog.
func (b *Backup) Summary() Summary {
	if b == nil {
		return Summary{}
	}
	return Summary{
		Books:        len(b.Books),
		Sources:      len(b.Sources),
		ReplaceRules: len(b.ReplaceRules),
		Bookmarks:    len(b.Bookmarks),
		ReadRecords:  len(b.ReadRecords),
		Keywords:     len(b.Keywords),
		DictRules:    len(b.DictRules),
		TxtTocRules:  len(b.TxtTocRules),
		RuleSubs:     len(b.RuleSubs),
		BookGroups:   len(b.BookGroups),
		Passthrough:  len(b.Passthrough),
		HasConfig:    b.Config != nil,
	}
}

// RestoreOptions configures Backup restoration.
type RestoreOptions struct {
	DeviceID        string
	SnapshotDir     string
	MaxSnapshots    int
	Secrets         host.Secrets
	AndroidPassword string
	Ignore          IgnoreOptions
	// Exact puts everything a backup holds back as it was, removing what the
	// backup does not have. It is for this device's own snapshots, which are
	// complete; Ignore does not apply.
	Exact bool
	// BeforeCommit is an optional test hook run inside the restore transaction right before Commit.
	BeforeCommit func() error
}

// BuildOptions configures Backup ZIP creation.
type BuildOptions struct {
	DeviceID string
}

// SnapshotInfo describes a local pre-restore snapshot file.
type SnapshotInfo struct {
	Name    string
	Path    string
	ModTime time.Time
	Size    int64
}

func validateZipEntry(f *zip.File) error {
	name := f.Name
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return ErrBackupAbsPath
	}
	if strings.Contains(name, "..") {
		for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
			if part == ".." {
				return ErrBackupTraversal
			}
		}
	}
	if f.Mode()&os.ModeSymlink != 0 {
		return ErrBackupSymlink
	}
	if f.UncompressedSize64 > maxSingleEntryBytes {
		return ErrBackupEntryTooLarge
	}
	return nil
}

// Parse reads and validates a Legado backup ZIP into memory without modifying the store.
func Parse(data []byte) (*Backup, error) {
	if len(data) == 0 {
		return nil, ErrInvalidBackup
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrInvalidBackup
	}

	b := &Backup{Passthrough: make(map[string][]byte)}
	var totalRead int64
	validEntries := 0

	for _, f := range zr.File {
		if err := validateZipEntry(f); err != nil {
			return nil, err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		// Only root-level files are valid Legado backup entries.
		if strings.ContainsAny(f.Name, `/\`) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, ErrBackupUnzip
		}
		content, err := io.ReadAll(io.LimitReader(rc, maxSingleEntryBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, ErrBackupRead
		}
		if len(content) > maxSingleEntryBytes {
			return nil, ErrBackupEntryTooLarge
		}
		totalRead += int64(len(content))
		if totalRead > maxTotalUncompressed {
			return nil, ErrBackupTooLarge
		}

		name := f.Name
		if knownEntityFiles[name] {
			validEntries++
			if err := parseKnownEntry(b, name, content); err != nil {
				return nil, err
			}
			continue
		}
		// Store standard passthrough files and any unknown root-level file verbatim.
		if isRecognizedPassthrough(name) || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".xml") {
			validEntries++
			b.Passthrough[name] = content
		}
	}

	if validEntries == 0 {
		return nil, ErrInvalidBackup
	}
	return b, nil
}

func isRecognizedPassthrough(name string) bool {
	switch name {
	case "rssSources.json", "rssStar.json",
		"httpTTS.json", "keyboardAssists.json", "servers.json", "directLinkUploadRule.json",
		"readConfig.json", "shareReadConfig.json", "themeConfig.json", "coverRule.json",
		"videoConfig.xml":
		return true
	}
	return false
}

func parseKnownEntry(b *Backup, name string, content []byte) error {
	switch name {
	case "bookshelf.json":
		objs, err := parseJSONObjectArray(content, name)
		if err != nil {
			return err
		}
		for _, o := range objs {
			bk, err := model.ParseBook(jre.JSON(o))
			if err != nil {
				return &EntryParseError{Entry: "bookshelf.json", Err: err}
			}
			if bk.URL == "" {
				continue
			}
			bk.Type = upgradeBookType(bk.Type, bk.Origin)
			b.Books = append(b.Books, bk)
		}
	case "bookSource.json":
		srcs, err := model.ParseSources(string(content))
		if err != nil {
			return &EntryParseError{Entry: "bookSource.json", Err: err}
		}
		b.Sources = srcs
	case "replaceRule.json":
		rules, _, err := model.ParseReplaceRules(string(content))
		if err != nil {
			return &EntryParseError{Entry: "replaceRule.json", Err: err}
		}
		b.ReplaceRules = rules
	case "bookmark.json":
		objs, err := parseJSONObjectArray(content, name)
		if err != nil {
			return err
		}
		for _, o := range objs {
			bm := &model.Bookmark{}
			bm.Extra = decodeBookmark(o, bm)
			b.Bookmarks = append(b.Bookmarks, bm)
		}
	case "readRecord.json":
		var rows []store.ReadRecordRow
		if err := json.Unmarshal(content, &rows); err != nil {
			return &EntryParseError{Entry: "readRecord.json", Err: err}
		}
		b.ReadRecords = rows
	case "searchHistory.json":
		var kws []store.SearchKeyword
		if err := json.Unmarshal(content, &kws); err != nil {
			return &EntryParseError{Entry: "searchHistory.json", Err: err}
		}
		b.Keywords = kws
	case "dictRule.json":
		rules, _, err := model.ParseDictRules(string(content))
		if err != nil {
			return &EntryParseError{Entry: "dictRule.json", Err: err}
		}
		b.DictRules = rules
	case "txtTocRule.json":
		rules, _, err := model.ParseTxtTocRules(content)
		if err != nil {
			return &EntryParseError{Entry: "txtTocRule.json", Err: err}
		}
		b.TxtTocRules = rules
	case "sourceSub.json":
		rules, _, err := model.ParseRuleSubs(content)
		if err != nil {
			return &EntryParseError{Entry: "sourceSub.json", Err: err}
		}
		b.RuleSubs = rules
	case "bookGroup.json":
		var rawList []json.RawMessage
		if err := json.Unmarshal(content, &rawList); err != nil {
			return &EntryParseError{Entry: "bookGroup.json", Err: err}
		}
		for i, raw := range rawList {
			var g model.BookGroup
			if err := json.Unmarshal(raw, &g); err != nil {
				return &EntryParseError{Entry: "bookGroup.json", Index: i + 1, Err: err}
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var m map[string]any
			if err := dec.Decode(&m); err != nil {
				return &EntryParseError{Entry: "bookGroup.json", Index: i + 1, Err: err}
			}
			b.BookGroups = append(b.BookGroups, BookGroupRecord{BookGroup: g, Raw: m})
		}
	case "config.xml":
		cm, err := parseConfigXML(content)
		if err != nil {
			return err
		}
		b.Config = cm
		b.ConfigRaw = content
	}
	return nil
}

func parseJSONObjectArray(content []byte, name string) ([]*jre.Object, error) {
	v, err := jre.ParseJSON(strings.TrimPrefix(string(content), "\ufeff"))
	if err != nil {
		return nil, &EntryParseError{Entry: name, Err: err}
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s 格式无效：应为 JSON 数组", name)
	}
	out := make([]*jre.Object, 0, len(arr))
	for _, item := range arr {
		if o, ok := item.(*jre.Object); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

func decodeBookmark(o *jre.Object, bm *model.Bookmark) *jre.Object {
	extra := jre.NewObject()
	for _, k := range o.Keys() {
		v, _ := o.Get(k)
		switch k {
		case "time":
			bm.Time = toInt64(v)
		case "bookName":
			bm.BookName = jre.ToString(v)
		case "bookAuthor":
			bm.BookAuthor = jre.ToString(v)
		case "chapterIndex":
			bm.ChapterIndex = int(toInt64(v))
		case "chapterPos":
			bm.ChapterPos = int(toInt64(v))
		case "chapterName":
			bm.ChapterName = jre.ToString(v)
		case "bookText":
			bm.BookText = jre.ToString(v)
		case "content":
			bm.Content = jre.ToString(v)
		default:
			extra.Set(k, v)
		}
	}
	if len(extra.Keys()) == 0 {
		return nil
	}
	return extra
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		return 0
	}
}

// upgradeBookType upgrades Android legacy book types (type < 8) to the bitmask format.
func upgradeBookType(t int, origin string) int {
	if t >= 8 {
		return t
	}
	switch t {
	case 1: // BookSourceType.audio
		out := model.BookAudio
		if origin == model.LocalOrigin || strings.HasPrefix(origin, "webDav::") {
			out |= model.BookLocal
		}
		return out
	case 2: // BookSourceType.image
		return model.BookImage
	case 3: // BookSourceType.file
		return model.BookWebFile
	}
	out := model.BookText
	if origin == model.LocalOrigin || strings.HasPrefix(origin, "webDav::") {
		out |= model.BookLocal
	}
	return out
}

func isLocalBook(bk *model.Book) bool {
	return bk.Origin == model.LocalOrigin || bk.Type&model.BookLocal != 0
}

// Restore writes a parsed Backup into s atomically after saving a local snapshot.
func Restore(s *store.Store, b *Backup, opts RestoreOptions) (string, error) {
	if s == nil || b == nil {
		return "", ErrBackupEmpty
	}
	if opts.Exact {
		opts.Ignore = IgnoreOptions{}
	}
	maxSnaps := opts.MaxSnapshots
	if maxSnaps <= 0 {
		maxSnaps = DefaultMaxSnapshots
	}

	// Step 2: create pre-restore snapshot. Failure aborts restore before touching DB.
	var snapPath string
	if strings.TrimSpace(opts.SnapshotDir) != "" {
		var err error
		snapPath, err = CreateSnapshot(s, opts.SnapshotDir, opts.DeviceID, maxSnaps)
		if err != nil {
			return "", &RestoreStepError{Step: RestoreStepSnapshot, Err: err}
		}
	}

	localDeviceID := strings.TrimSpace(opts.DeviceID)
	if localDeviceID == "" {
		localDeviceID, _, _ = s.Setting(model.SettingDeviceID)
	}

	// Step 3: single atomic SQLite transaction.
	var importedWebDAVPass string
	err := s.ApplyBackup(func(tx *store.BackupTx) error {
		if opts.Exact {
			if err := clearForExact(tx, b); err != nil {
				return &RestoreStepError{Step: RestoreStepRevertSnapshot, Err: err}
			}
		}
		// Books
		for _, bk := range b.Books {
			if opts.Ignore.LocalBooks && isLocalBook(bk) {
				continue
			}
			if err := tx.UpsertBook(bk); err != nil {
				return &RestoreStepError{Step: RestoreStepBooks, Err: err}
			}
		}
		// Sources
		for _, src := range b.Sources {
			if err := tx.UpsertSource(src); err != nil {
				return &RestoreStepError{Step: RestoreStepSources, Err: err}
			}
		}
		// Replace rules
		for _, rr := range b.ReplaceRules {
			if err := tx.UpsertReplaceRule(rr); err != nil {
				return &RestoreStepError{Step: RestoreStepReplaceRules, Err: err}
			}
		}
		// Bookmarks
		for _, bm := range b.Bookmarks {
			if err := tx.UpsertBookmark(bm); err != nil {
				return &RestoreStepError{Step: RestoreStepBookmarks, Err: err}
			}
		}
		// Read records
		for _, rec := range b.ReadRecords {
			if err := tx.UpsertReadRecord(rec, localDeviceID); err != nil {
				return &RestoreStepError{Step: RestoreStepRecords, Err: err}
			}
		}
		// Search history
		for _, kw := range b.Keywords {
			if err := tx.UpsertSearchKeyword(kw); err != nil {
				return &RestoreStepError{Step: RestoreStepHistory, Err: err}
			}
		}
		// Dict rules
		for _, dr := range b.DictRules {
			if err := tx.UpsertDictRule(dr); err != nil {
				return &RestoreStepError{Step: RestoreStepDictRules, Err: err}
			}
		}
		if len(b.DictRules) > 0 {
			if err := tx.SetSetting(model.SettingDictRulesSeeded, "1"); err != nil {
				return err
			}
		}
		// TXT TOC rules
		for _, tr := range b.TxtTocRules {
			if err := tx.UpsertTxtTocRule(tr); err != nil {
				return &RestoreStepError{Step: RestoreStepTxtTocRules, Err: err}
			}
		}
		if err := tx.DeletePassthrough("txtTocRule.json"); err != nil {
			return err
		}
		for _, rs := range b.RuleSubs {
			if err := tx.UpsertRuleSub(rs); err != nil {
				return &RestoreStepError{Step: RestoreStepRuleSubs, Err: err}
			}
		}
		if err := tx.DeletePassthrough("sourceSub.json"); err != nil {
			return err
		}
		// Book groups
		for _, bg := range b.BookGroups {
			if err := tx.UpsertBookGroup(&bg.BookGroup); err != nil {
				return &RestoreStepError{Step: RestoreStepGroups, Err: err}
			}
		}
		// Passthrough files
		for name, data := range b.Passthrough {
			if opts.Ignore.ReadingConfig && (name == "readConfig.json" || name == "shareReadConfig.json") {
				continue
			}
			if opts.Ignore.ThemeConfig && name == "themeConfig.json" {
				continue
			}
			if opts.Ignore.CoverConfig && name == "coverRule.json" {
				continue
			}
			if err := tx.SetPassthrough(name, data); err != nil {
				return &RestoreStepError{Step: RestoreStepPassthrough, Name: name, Err: err}
			}
		}
		// config.xml
		if b.Config != nil {
			var err error
			importedWebDAVPass, err = applyConfigXML(tx, b.Config, opts)
			if err != nil {
				return &RestoreStepError{Step: RestoreStepConfig, Err: err}
			}
		}
		if err := tx.SetSetting(model.SettingLastBackup, strconv.FormatInt(time.Now().UnixMilli(), 10)); err != nil {
			return err
		}
		if opts.BeforeCommit != nil {
			if err := opts.BeforeCommit(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return snapPath, err
	}

	// Only import WebDAV password into host.Secrets if none is currently configured.
	if importedWebDAVPass != "" && opts.Secrets != nil {
		if existing, ok := opts.Secrets.Secret(WebDAVPasswordSecretKey); !ok || existing == "" {
			if err := opts.Secrets.SetSecret(WebDAVPasswordSecretKey, importedWebDAVPass); err != nil {
				return snapPath, &RestoreStepError{Step: RestoreStepPassword, Err: err}
			}
		}
	}
	return snapPath, nil
}

// mappedSettings are the settings config.xml carries.
var mappedSettings = []string{
	model.SettingEnableReadRecord, model.SettingSyncBookProgress, model.SettingSyncBookProgressPlus, model.SettingOnlyLatestBackup, model.SettingAutoCheckNewBackup,
	model.SettingWebDAVURL, model.SettingWebDAVAccount, model.SettingWebDAVDir,
	SettingSourceSort, SettingReadRecordSort,
	model.SearchScopeSetting,
	model.SettingReaderPrefs, model.SettingRawThreadCount, model.SettingRawPreDownloadNum, model.SettingRawThemeMode,
	model.SettingExportCharset, model.SettingExportUseReplace, model.SettingExportToWebDAV, model.SettingExportNoChapterName,
	model.SettingExportType, model.SettingBookExportFileName, model.SettingEpisodeExportFileName, model.SettingEnableCustomExport,
}

var exportBoolSettings = []string{
	model.SettingExportUseReplace, model.SettingExportToWebDAV, model.SettingExportNoChapterName, model.SettingEnableCustomExport,
}

var exportStringSettings = []string{
	model.SettingExportCharset, model.SettingBookExportFileName, model.SettingEpisodeExportFileName,
}

func clearForExact(tx *store.BackupTx, b *Backup) error {
	books := make(map[string]bool, len(b.Books))
	for _, bk := range b.Books {
		books[bk.URL] = true
	}
	sources := make(map[string]bool, len(b.Sources))
	for _, src := range b.Sources {
		sources[src.URL] = true
	}
	if err := tx.KeepOnly(books, sources); err != nil {
		return err
	}
	for _, k := range mappedSettings {
		if err := tx.DeleteSetting(k); err != nil {
			return err
		}
	}
	return nil
}

func applyConfigXML(tx *store.BackupTx, incoming *configMap, opts RestoreOptions) (string, error) {
	// Merge into existing passthrough config.xml if present so unrelated keys survive.
	base := newConfigMap()
	if raw, ok, err := tx.Passthrough("config.xml"); err == nil && ok && len(raw) > 0 {
		if parsed, err := parseConfigXML(raw); err == nil {
			base = parsed
		}
	}

	// Never overwrite device identity / local-only keys.
	neverKeys := map[string]bool{
		model.SettingDeviceID:         true,
		model.SettingWebDAVDeviceName: true,
		"web_dav_password":            true,
		"backupUri":                   true,
		"defaultBookTreeUri":          true,
		"defaultCover":                true,
		"defaultCoverDark":            true,
		"launcherIcon":                true,
		"bitmapCacheSize":             true,
		"webServiceWakeLock":          true,
		"readAloudWakeLock":           true,
		"audioPlayWakeLock":           true,
	}

	for _, k := range incoming.order {
		if neverKeys[k] {
			continue
		}
		if opts.Ignore.ThemeMode && k == "themeMode" {
			continue
		}
		if opts.Ignore.ThreadCount && k == "threadCount" {
			continue
		}
		if opts.Ignore.ReadingConfig && (k == "mygo_reader_prefs" || isClickActionKey(k) || k == "doubleHorizontalPage" || k == "autoReadSpeed") {
			continue
		}
		if opts.Ignore.ThemeConfig && isThemeConfigKey(k) {
			continue
		}
		if opts.Ignore.CoverConfig && isCoverConfigKey(k) {
			continue
		}
		if opts.Ignore.BookshelfLayout && (k == "bookshelfLayout" || k == "bookshelfSort") {
			continue
		}
		e, _ := incoming.get(k)
		base.set(e)
	}

	// Persist merged config.xml without web_dav_password.
	base.delete("web_dav_password")
	mergedXML, err := marshalConfigXML(base)
	if err != nil {
		return "", err
	}
	if err := tx.SetPassthrough("config.xml", mergedXML); err != nil {
		return "", err
	}

	// Apply mapped settings — only overwrite when key is actually present in incoming XML.
	for _, k := range []string{model.SettingEnableReadRecord, model.SettingSyncBookProgress, model.SettingSyncBookProgressPlus, model.SettingOnlyLatestBackup, model.SettingAutoCheckNewBackup} {
		if val, ok := incoming.getBool(k); ok {
			if err := tx.SetSetting(k, strconv.FormatBool(val)); err != nil {
				return "", err
			}
		}
	}
	for _, k := range []string{model.SettingWebDAVURL, model.SettingWebDAVAccount, model.SettingWebDAVDir} {
		if val, ok := incoming.getString(k); ok {
			if err := tx.SetSetting(k, val); err != nil {
				return "", err
			}
		}
	}
	for _, k := range exportBoolSettings {
		if val, ok := incoming.getBool(k); ok {
			if err := tx.SetSetting(k, strconv.FormatBool(val)); err != nil {
				return "", err
			}
		}
	}
	for _, k := range exportStringSettings {
		if val, ok := incoming.getString(k); ok {
			if err := tx.SetSetting(k, val); err != nil {
				return "", err
			}
		}
	}
	if val, ok := incoming.getInt(model.SettingExportType); ok {
		if err := tx.SetSetting(model.SettingExportType, strconv.Itoa(val)); err != nil {
			return "", err
		}
	}
	if val, ok := incoming.getString("mygo_source_sort"); ok {
		if err := tx.SetSetting(SettingSourceSort, val); err != nil {
			return "", err
		}
	}
	if val, ok := incoming.getString("mygo_read_record_sort"); ok {
		if err := tx.SetSetting(SettingReadRecordSort, val); err != nil {
			return "", err
		}
	}
	if val, ok := incoming.getString(model.SearchScopeSetting); ok {
		if err := tx.SetSetting(model.SearchScopeSetting, val); err != nil {
			return "", err
		}
	}

	// Update reader_prefs_v1 JSON if any mapped reader preference is present.
	prefsRaw := make(map[string]any)
	if existing, ok, _ := tx.Setting(model.SettingReaderPrefs); ok && existing != "" {
		_ = json.Unmarshal([]byte(existing), &prefsRaw)
	}
	prefsChanged := false
	mygoHasPrefs := false
	mygoHasThemeMode := false
	mygoDarkUI := false

	if !opts.Ignore.ReadingConfig {
		if rawMygo, ok := incoming.getString("mygo_reader_prefs"); ok && rawMygo != "" {
			var mp map[string]any
			if err := json.Unmarshal([]byte(rawMygo), &mp); err == nil {
				// This JSON also carries settings that have ignore options of their own.
				if opts.Ignore.ThemeMode {
					delete(mp, "darkUi")
					delete(mp, "themeMode")
					delete(mp, "themeId") // the reader theme goes with day or night
					delete(mp, "lightTheme")
					delete(mp, "darkTheme")
				} else {
					if _, ok := mp["themeMode"]; ok {
						mygoHasThemeMode = true
					}
					if dark, ok := mp["darkUi"].(bool); ok {
						mygoDarkUI = dark
					}
					mygoHasPrefs = true
				}
				if opts.Ignore.ThreadCount {
					delete(mp, "threadCount")
				}
				if opts.Ignore.BookshelfLayout {
					delete(mp, "bookshelfLayout")
					delete(mp, "bookshelfSort")
				}
				for k, v := range mp {
					prefsRaw[k] = v
				}
				prefsChanged = true
			}
		}
		if conv, ok := incoming.getInt("chineseConverterType"); ok {
			prefsRaw["chineseConverterType"] = conv
			prefsChanged = true
		}
		if dp, ok := incoming.getString("doubleHorizontalPage"); ok {
			switch dp {
			case "0", "1", "2", "3":
				prefsRaw["doublePage"] = dp
			default:
				prefsRaw["doublePage"] = "0"
			}
			prefsChanged = true
		}
		if sp, ok := incoming.getInt("autoReadSpeed"); ok {
			prefsRaw["autoReadSpeed"] = model.Clamp(sp, 1, 600)
			prefsChanged = true
		}
		var actions [9]int
		anyAction := false
		if existingArr, ok := prefsRaw["clickActions"].([]any); ok && len(existingArr) == 9 {
			for i := 0; i < 9; i++ {
				if f, ok := existingArr[i].(float64); ok {
					actions[i] = int(f)
				}
			}
		}
		for i, k := range clickActionKeys {
			if v, ok := incoming.getInt(k); ok {
				actions[i] = v
				anyAction = true
			}
		}
		if anyAction {
			// Ensure at least one slot opens the menu (0).
			hasMenu := false
			for _, a := range actions {
				if a == 0 {
					hasMenu = true
					break
				}
			}
			if !hasMenu {
				actions[4] = 0
			}
			prefsRaw["clickActions"] = actions
			prefsChanged = true
		}
	}
	if !opts.Ignore.ThemeMode {
		if tm, ok := incoming.getString("themeMode"); ok {
			localMode, rawKeep := androidThemeModeToLocal(tm)
			_ = tx.SetSetting(model.SettingRawThemeMode, rawKeep)
			// Older MyGo backups lack themeMode in mygo_reader_prefs; when its
			// darkUi agrees with config.xml, leave the raw JSON unchanged.
			legacyMatch := mygoHasPrefs && !mygoHasThemeMode &&
				((localMode == "light" && !mygoDarkUI) || (localMode == "dark" && mygoDarkUI))
			if !legacyMatch {
				prefsRaw["themeMode"] = localMode
				prefsRaw["darkUi"] = localMode == "dark"
				prefsChanged = true
			}
		}
	}
	if !opts.Ignore.ThreadCount {
		if tc, ok := incoming.getInt("threadCount"); ok {
			// Preserve raw value when out of local range [1,16].
			if tc < model.MinThreads || tc > model.MaxThreads {
				_ = tx.SetSetting(model.SettingRawThreadCount, strconv.Itoa(tc))
			} else {
				_ = tx.SetSetting(model.SettingRawThreadCount, "")
			}
			prefsRaw["threadCount"] = model.Clamp(tc, model.MinThreads, model.MaxThreads)
			prefsChanged = true
		}
	}
	if pd, ok := incoming.getInt("preDownloadNum"); ok {
		// Preserve raw value when out of local range [0,20].
		if pd < model.MinPreDownloadNum || pd > model.MaxPreDownloadNum {
			_ = tx.SetSetting(model.SettingRawPreDownloadNum, strconv.Itoa(pd))
		} else {
			_ = tx.SetSetting(model.SettingRawPreDownloadNum, "")
		}
		prefsRaw["preDownloadNum"] = model.Clamp(pd, model.MinPreDownloadNum, model.MaxPreDownloadNum)
		prefsChanged = true
	}

	if !opts.Ignore.BookshelfLayout {
		if layout, ok := incoming.getInt("bookshelfLayout"); ok {
			prefsRaw["bookshelfLayout"] = model.Clamp(layout, model.MinBookshelfLayout, model.MaxBookshelfLayout)
			prefsChanged = true
		}
		if sortMode, ok := incoming.getInt("bookshelfSort"); ok {
			prefsRaw["bookshelfSort"] = model.Clamp(sortMode, model.MinBookshelfSort, model.MaxBookshelfSort)
			prefsChanged = true
		}
	}

	if prefsChanged {
		if pb, err := json.Marshal(prefsRaw); err == nil {
			if err := tx.SetSetting(model.SettingReaderPrefs, string(pb)); err != nil {
				return "", err
			}
		}
	}

	// Decrypt web_dav_password only if present; caller checks whether local secret is already set.
	if enc, ok := incoming.getString("web_dav_password"); ok && enc != "" {
		if dec, err := DecryptBackupAES(enc, opts.AndroidPassword); err == nil && dec != "" {
			return dec, nil
		}
		// Fallback: default empty Android key if caller provided a custom one.
		if opts.AndroidPassword != "" {
			if dec, err := DecryptBackupAES(enc, ""); err == nil && dec != "" {
				return dec, nil
			}
		}
	}
	return "", nil
}

func isClickActionKey(k string) bool {
	for _, ck := range clickActionKeys {
		if k == ck {
			return true
		}
	}
	return false
}

func isThemeConfigKey(k string) bool {
	return strings.HasPrefix(k, "colorPrimary") ||
		strings.HasPrefix(k, "colorAccent") ||
		strings.HasPrefix(k, "colorBackground") ||
		strings.HasPrefix(k, "colorBottomBackground") ||
		k == "bgImage" || k == "bgImageN"
}

func isCoverConfigKey(k string) bool {
	return k == "useDefaultCover" || k == "loadCoverOnlyWifi" ||
		k == "showBookName" || k == "showAuthor"
}

// Build serializes the store into a Legado-compatible backup ZIP.
func Build(s *store.Store, opts BuildOptions) ([]byte, error) {
	if s == nil {
		return nil, ErrDatabaseNotOpen
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	writeEntry := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}

	// Books (omit if empty)
	if books, err := s.Books(); err != nil {
		return nil, err
	} else if len(books) > 0 {
		items := make([]any, 0, len(books))
		for _, bk := range books {
			o := jre.NewObject()
			if parsed, err := jre.ParseJSON(bk.JSON()); err == nil {
				if po, ok := parsed.(*jre.Object); ok {
					o = po
				}
			}
			items = append(items, o)
		}
		if err := writeEntry("bookshelf.json", []byte(jre.JSON(items))); err != nil {
			return nil, err
		}
	}

	// Book sources (omit if empty)
	if srcs, err := s.Sources(); err != nil {
		return nil, err
	} else if len(srcs) > 0 {
		items := make([]any, 0, len(srcs))
		for _, src := range srcs {
			if src != nil {
				items = append(items, src.Object())
			}
		}
		if err := writeEntry("bookSource.json", []byte(jre.JSON(items))); err != nil {
			return nil, err
		}
	}

	// Replace rules (omit if empty)
	if rules, err := s.ReplaceRules(); err != nil {
		return nil, err
	} else if len(rules) > 0 {
		if err := writeEntry("replaceRule.json", []byte(model.ReplaceRulesJSON(rules))); err != nil {
			return nil, err
		}
	}

	// Bookmarks (omit if empty)
	if bms, err := s.Bookmarks(); err != nil {
		return nil, err
	} else if len(bms) > 0 {
		if err := writeEntry("bookmark.json", []byte(model.BookmarksJSON(bms))); err != nil {
			return nil, err
		}
	}

	// Read records (omit if empty)
	if recs, err := s.ReadRecordRows(); err != nil {
		return nil, err
	} else if len(recs) > 0 {
		b, err := json.Marshal(recs)
		if err != nil {
			return nil, err
		}
		if err := writeEntry("readRecord.json", b); err != nil {
			return nil, err
		}
	}

	// Search history (omit if empty)
	if kws, err := s.SearchKeywords(); err != nil {
		return nil, err
	} else if len(kws) > 0 {
		b, err := json.Marshal(kws)
		if err != nil {
			return nil, err
		}
		if err := writeEntry("searchHistory.json", b); err != nil {
			return nil, err
		}
	}

	// Dict rules (omit if empty)
	if drs, err := s.DictRules(); err != nil {
		return nil, err
	} else if len(drs) > 0 {
		if err := writeEntry("dictRule.json", []byte(model.DictRulesJSON(drs))); err != nil {
			return nil, err
		}
	}

	// TXT TOC rules (omit if empty)
	if rules, err := s.TxtTocRules(); err != nil {
		return nil, err
	} else if len(rules) > 0 {
		if err := writeEntry("txtTocRule.json", []byte(model.TxtTocRulesJSON(rules))); err != nil {
			return nil, err
		}
	}

	// Rule subscriptions (omit if empty)
	if subs, err := s.RuleSubs(); err != nil {
		return nil, err
	} else if len(subs) > 0 {
		if err := writeEntry("sourceSub.json", []byte(model.RuleSubsJSON(subs))); err != nil {
			return nil, err
		}
	}

	// Book groups (omit if empty)
	if groups, err := s.BookGroups(); err != nil {
		return nil, err
	} else if len(groups) > 0 {
		items := make([]map[string]any, 0, len(groups))
		for _, g := range groups {
			m := map[string]any{
				"groupId":       g.GroupID,
				"groupName":     g.GroupName,
				"order":         g.Order,
				"enableRefresh": g.EnableRefresh,
				"show":          g.Show,
				"bookSort":      g.BookSort,
			}
			if g.Cover != "" {
				m["cover"] = g.Cover
			}
			if g.Extra != "" {
				var ext map[string]json.RawMessage
				if err := json.Unmarshal([]byte(g.Extra), &ext); err == nil {
					for k, v := range ext {
						if _, exists := m[k]; !exists {
							m[k] = v
						}
					}
				}
			}
			items = append(items, m)
		}
		b, err := json.Marshal(items)
		if err != nil {
			return nil, err
		}
		if err := writeEntry("bookGroup.json", b); err != nil {
			return nil, err
		}
	}

	// Passthrough files (except config.xml, which is merged below).
	passthrough, err := s.Passthroughs()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(passthrough))
	for name := range passthrough {
		if name != "config.xml" && !knownEntityFiles[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := writeEntry(name, passthrough[name]); err != nil {
			return nil, err
		}
	}

	// config.xml (always written, never includes web_dav_password).
	settings, err := s.Settings()
	if err != nil {
		return nil, err
	}
	cm := newConfigMap()
	if raw, ok := passthrough["config.xml"]; ok && len(raw) > 0 {
		if parsed, err := parseConfigXML(raw); err == nil {
			cm = parsed
		}
	}
	writeConfigFromSettings(cm, settings)
	cm.delete("web_dav_password")
	cfgBytes, err := marshalConfigXML(cm)
	if err != nil {
		return nil, err
	}
	if err := writeEntry("config.xml", cfgBytes); err != nil {
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func androidThemeModeToLocal(tm string) (mode, rawKeep string) {
	switch strings.TrimSpace(tm) {
	case "0":
		return "system", ""
	case "1":
		return "light", ""
	case "2":
		return "dark", ""
	case "3":
		return "light", "3"
	default:
		return "system", ""
	}
}

func localThemeModeToAndroid(mode string) string {
	switch mode {
	case "light":
		return "1"
	case "dark":
		return "2"
	default:
		return "0"
	}
}

func writeConfigFromSettings(cm *configMap, settings map[string]string) {
	// Boolean mapped settings (only write if present in settings).
	for _, k := range []string{model.SettingEnableReadRecord, model.SettingSyncBookProgress, model.SettingSyncBookProgressPlus, model.SettingOnlyLatestBackup, model.SettingAutoCheckNewBackup} {
		if raw, ok := settings[k]; ok && raw != "" {
			if b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(raw))); err == nil {
				cm.setBool(k, b)
			}
		}
	}
	for _, k := range []string{model.SettingWebDAVURL, model.SettingWebDAVAccount, model.SettingWebDAVDir} {
		// An empty folder is a choice of its own: the server's root.
		if raw, ok := settings[k]; ok && (raw != "" || k == model.SettingWebDAVDir) {
			cm.setString(k, raw)
		}
	}
	for _, k := range exportBoolSettings {
		if raw, ok := settings[k]; ok && raw != "" {
			if b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(raw))); err == nil {
				cm.setBool(k, b)
			}
		}
	}
	for _, k := range exportStringSettings {
		if raw, ok := settings[k]; ok && (raw != "" || k != model.SettingExportCharset) {
			cm.setString(k, raw)
		}
	}
	if raw, ok := settings[model.SettingExportType]; ok && raw != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			cm.setInt(model.SettingExportType, n)
		}
	}
	if raw, ok := settings[SettingSourceSort]; ok && raw != "" {
		cm.setString("mygo_source_sort", raw)
	}
	if raw, ok := settings[SettingReadRecordSort]; ok && raw != "" {
		cm.setString("mygo_read_record_sort", raw)
	}
	scope := model.ParseSearchScope(settings[model.SearchScopeSetting])
	cm.setString(model.SearchScopeSetting, string(scope))
	cm.setString("searchGroup", scope.SingleGroup())

	// Reader prefs -> Android config.xml types (strictly <string> for themeMode, <int> for getPrefInt keys).
	if rawPrefs, ok := settings[model.SettingReaderPrefs]; ok && rawPrefs != "" {
		var prefs map[string]any
		if err := json.Unmarshal([]byte(rawPrefs), &prefs); err == nil {
			mode := ""
			if rawMode, ok := prefs["themeMode"]; ok {
				if m, ok := rawMode.(string); ok {
					switch m {
					case "system", "light", "dark":
						mode = m
					default:
						mode = "system"
					}
				} else {
					mode = "system"
				}
			} else if dark, ok := prefs["darkUi"].(bool); ok {
				if dark {
					mode = "dark"
				} else {
					mode = "light"
				}
			}
			if mode != "" {
				outMode := localThemeModeToAndroid(mode)
				if mode == "light" && strings.TrimSpace(settings[model.SettingRawThemeMode]) == "3" {
					outMode = "3"
				}
				cm.setString("themeMode", outMode)
			}
			if v, ok := prefs["chineseConverterType"].(float64); ok {
				cm.setInt("chineseConverterType", int(v))
			}
			if dp, ok := prefs["doublePage"].(string); ok {
				switch dp {
				case "0", "1", "2", "3":
				default:
					dp = "0"
				}
				cm.setString("doubleHorizontalPage", dp)
			}
			if v, ok := prefs["autoReadSpeed"].(float64); ok {
				cm.setInt("autoReadSpeed", int(v))
			}
			if v, ok := prefs["threadCount"].(float64); ok {
				outTC := int(v)
				// If user never modified an out-of-range backup value locally, write back raw value.
				if rawTC := strings.TrimSpace(settings[model.SettingRawThreadCount]); rawTC != "" {
					if n, err := strconv.Atoi(rawTC); err == nil {
						if outTC == model.Clamp(n, model.MinThreads, model.MaxThreads) {
							outTC = n
						}
					}
				}
				cm.setInt("threadCount", outTC)
			}
			if v, ok := prefs["bookshelfLayout"].(float64); ok {
				cm.setInt("bookshelfLayout", model.Clamp(int(v), model.MinBookshelfLayout, model.MaxBookshelfLayout))
			}
			if v, ok := prefs["bookshelfSort"].(float64); ok {
				cm.setInt("bookshelfSort", model.Clamp(int(v), model.MinBookshelfSort, model.MaxBookshelfSort))
			}
			if v, ok := prefs["preDownloadNum"].(float64); ok {
				outPD := int(v)
				if rawPD := strings.TrimSpace(settings[model.SettingRawPreDownloadNum]); rawPD != "" {
					if n, err := strconv.Atoi(rawPD); err == nil {
						if outPD == model.Clamp(n, model.MinPreDownloadNum, model.MaxPreDownloadNum) {
							outPD = n
						}
					}
				}
				cm.setInt("preDownloadNum", outPD)
			}
			if arr, ok := prefs["clickActions"].([]any); ok && len(arr) == 9 {
				for i, k := range clickActionKeys {
					if f, ok := arr[i].(float64); ok {
						cm.setInt(k, int(f))
					}
				}
			}
			cm.setString("mygo_reader_prefs", rawPrefs)
		}
	} else {
		// Still ensure existing themeMode/int keys in base XML are emitted with Android's required tag types.
		if e, ok := cm.get("themeMode"); ok {
			cm.setString("themeMode", e.Value)
		}
		for _, k := range append([]string{"chineseConverterType", "threadCount", "preDownloadNum", "bookshelfLayout", "bookshelfSort"}, clickActionKeys[:]...) {
			if n, ok := cm.getInt(k); ok {
				cm.setInt(k, n)
			}
		}
	}
}

// CreateSnapshot saves an atomic local backup ZIP under dir and prunes old snapshots.
func CreateSnapshot(s *store.Store, dir, deviceID string, maxKeep int) (string, error) {
	if maxKeep <= 0 {
		maxKeep = DefaultMaxSnapshots
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := Build(s, BuildOptions{DeviceID: deviceID})
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("pre-restore-%s.zip", time.Now().Format("20060102-150405.000"))
	finalPath := filepath.Join(dir, name)
	tmpFile, err := os.CreateTemp(dir, ".pre-restore-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	pruneSnapshots(dir, maxKeep)
	return finalPath, nil
}

func pruneSnapshots(dir string, maxKeep int) {
	snaps, err := ListSnapshots(dir)
	if err != nil || len(snaps) <= maxKeep {
		return
	}
	for _, old := range snaps[maxKeep:] {
		_ = os.Remove(old.Path)
	}
}

// ListSnapshots returns pre-restore snapshots under dir, newest first.
func ListSnapshots(dir string) ([]SnapshotInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []SnapshotInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "pre-restore-") || !strings.HasSuffix(e.Name(), ".zip") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, SnapshotInfo{
			Name:    e.Name(),
			Path:    filepath.Join(dir, e.Name()),
			ModTime: info.ModTime(),
			Size:    info.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}
