package model

// SQLite settings keys shared across packages. The string values live in user
// databases and must never change.
const (
	SettingReaderPrefs          = "reader_prefs_v1"
	SettingRawThemeMode         = "backup_raw_themeMode"
	SettingRawThreadCount       = "backup_raw_threadCount"
	SettingRawPreDownloadNum    = "backup_raw_preDownloadNum"
	SettingDictRulesSeeded      = "dictRulesSeeded"
	SettingLastBackup           = "lastBackup"
	SettingDeviceID             = "deviceId"
	SettingWebDAVURL            = "web_dav_url"
	SettingWebDAVAccount        = "web_dav_account"
	SettingWebDAVDir            = "webDavDir"
	SettingWebDAVDeviceName     = "webDavDeviceName"
	SettingSyncBookProgress     = "syncBookProgress"
	SettingSyncBookProgressPlus = "syncBookProgressPlus"
	SettingOnlyLatestBackup     = "onlyLatestBackup"
	SettingAutoCheckNewBackup   = "autoCheckNewBackup"
	SettingEnableReadRecord     = "enableReadRecord"

	// Export keys use Android's PreferKey names so config.xml round-trips them.
	SettingExportCharset         = "exportCharset"
	SettingExportUseReplace      = "exportUseReplace"
	SettingExportToWebDAV        = "webDavCacheBackup"
	SettingExportNoChapterName   = "exportNoChapterName"
	SettingExportType            = "exportType" // 0 = txt, 1 = epub
	SettingBookExportFileName    = "bookExportFileName"
	SettingEpisodeExportFileName = "episodeExportFileName"
	SettingEnableCustomExport    = "enableCustomExport"
	// SQLite-only last inputs of the custom export dialog (not Android config.xml keys).
	SettingExportScope    = "mygo_export_scope"
	SettingExportEpubSize = "mygo_export_epub_size"
)
