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
)
