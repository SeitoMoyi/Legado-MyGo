package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/backup"
	"legado-mygo/core/host"
)

const (
	backupIgnoreSettingKey = "backup_restore_ignore_v1"
	backupLastCheckKey     = "backup_last_checked_remote_ms"
)

type backupState struct {
	app *App

	// Form signals
	url        *myui.Signal[string]
	account    *myui.Signal[string]
	password   *myui.Signal[string]
	subDir     *myui.Signal[string]
	deviceName *myui.Signal[string]

	// Option toggles
	syncProgress     *myui.Signal[bool]
	syncProgressPlus *myui.Signal[bool]
	autoCheckNew     *myui.Signal[bool]
	onlyLatest       *myui.Signal[bool]

	// Ignore options dialog
	ignoreOpen   *myui.Signal[bool]
	ignoreRead   *myui.Signal[bool]
	ignoreMode   *myui.Signal[bool]
	ignoreTheme  *myui.Signal[bool]
	ignoreCover  *myui.Signal[bool]
	ignoreThread *myui.Signal[bool]
	ignoreLocal  *myui.Signal[bool]
	ignoreLayout *myui.Signal[bool]

	// Status & progress
	status   *myui.Signal[string]
	statusOK *myui.Signal[bool]
	busy     *myui.Signal[bool]
	busyText *myui.Signal[string]
	cancelFn context.CancelFunc
	runID    uint64
	daily    atomic.Bool // a daily backup is under way

	// Remote backup list dialog
	listOpen *myui.Signal[bool]
	list     *myui.Signal[[]backup.RemoteFile]

	// Snapshot list dialog
	snapOpen *myui.Signal[bool]
	snaps    *myui.Signal[[]backup.SnapshotInfo]

	// Restore preview confirmation dialog
	confirmOpen   *myui.Signal[bool]
	confirmSource *myui.Signal[string]
	confirmData   *backup.Backup
	confirmExact  *myui.Signal[bool] // a snapshot: put everything back as it was
	confirmSum    *myui.Signal[backup.Summary]

	// Configured indicator for Settings card & reader menu
	configured *myui.Signal[bool]

	// New backup prompt on launch
	newBackupOpen *myui.Signal[bool]
	newBackupFile *myui.Signal[backup.RemoteFile]
}

func newBackupState(a *App) *backupState {
	st := &backupState{
		app:              a,
		url:              myui.NewSignal(backup.DefaultWebDAVURL),
		account:          myui.NewSignal(""),
		password:         myui.NewSignal(""),
		subDir:           myui.NewSignal(backup.DefaultWebDAVSubDir),
		deviceName:       myui.NewSignal(defaultDeviceName()),
		syncProgress:     myui.NewSignal(true),
		syncProgressPlus: myui.NewSignal(false),
		autoCheckNew:     myui.NewSignal(true),
		onlyLatest:       myui.NewSignal(true),
		ignoreOpen:       myui.NewSignal(false),
		ignoreRead:       myui.NewSignal(false),
		ignoreMode:       myui.NewSignal(false),
		ignoreTheme:      myui.NewSignal(false),
		ignoreCover:      myui.NewSignal(false),
		ignoreThread:     myui.NewSignal(false),
		ignoreLocal:      myui.NewSignal(false),
		ignoreLayout:     myui.NewSignal(false),
		status:           myui.NewSignal(""),
		statusOK:         myui.NewSignal(false),
		busy:             myui.NewSignal(false),
		busyText:         myui.NewSignal(""),
		listOpen:         myui.NewSignal(false),
		list:             myui.NewSignalFunc([]backup.RemoteFile(nil), nil),
		snapOpen:         myui.NewSignal(false),
		snaps:            myui.NewSignalFunc([]backup.SnapshotInfo(nil), nil),
		confirmOpen:      myui.NewSignal(false),
		confirmSource:    myui.NewSignal(""),
		confirmExact:     myui.NewSignal(false),
		confirmSum:       myui.NewSignal(backup.Summary{}),
		configured:       myui.NewSignal(false),
		newBackupOpen:    myui.NewSignal(false),
		newBackupFile:    myui.NewSignal(backup.RemoteFile{}),
	}
	st.loadFromStore()
	return st
}

func defaultDeviceName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(h)
}

func (st *backupState) secrets() host.Secrets {
	if st.app.cfg.Engine != nil && st.app.cfg.Engine.Host.Secrets != nil {
		return st.app.cfg.Engine.Host.Secrets
	}
	return nil
}

func (st *backupState) snapshotDir() string {
	if strings.TrimSpace(st.app.cfg.UserDataDir) == "" {
		return ""
	}
	return filepath.Join(st.app.cfg.UserDataDir, "backups")
}

func (st *backupState) loadFromStore() {
	db := st.app.cfg.Store
	if db == nil {
		return
	}
	st.url.Set(backup.DefaultWebDAVURL)
	st.account.Set("")
	st.subDir.Set(backup.DefaultWebDAVSubDir)
	if v, ok, _ := db.Setting("web_dav_url"); ok && strings.TrimSpace(v) != "" {
		st.url.Set(v)
	}
	if v, ok, _ := db.Setting("web_dav_account"); ok {
		st.account.Set(v)
	}
	if v, ok, _ := db.Setting("webDavDir"); ok {
		st.subDir.Set(v)
	}
	if v, ok, _ := db.Setting("webDavDeviceName"); ok {
		st.deviceName.Set(v)
	}
	if sec := st.secrets(); sec != nil {
		if pw, ok := sec.Secret(backup.WebDAVPasswordSecretKey); ok {
			st.password.Set(pw)
		}
	}
	st.syncProgress.Set(readBoolSetting(db, "syncBookProgress", true))
	st.syncProgressPlus.Set(readBoolSetting(db, "syncBookProgressPlus", false))
	st.autoCheckNew.Set(readBoolSetting(db, "autoCheckNewBackup", true))
	st.onlyLatest.Set(readBoolSetting(db, "onlyLatestBackup", true))

	if raw, ok, _ := db.Setting(backupIgnoreSettingKey); ok && raw != "" {
		var ig backup.IgnoreOptions
		if err := json.Unmarshal([]byte(raw), &ig); err == nil {
			st.ignoreRead.Set(ig.ReadingConfig)
			st.ignoreMode.Set(ig.ThemeMode)
			st.ignoreTheme.Set(ig.ThemeConfig)
			st.ignoreCover.Set(ig.CoverConfig)
			st.ignoreThread.Set(ig.ThreadCount)
			st.ignoreLocal.Set(ig.LocalBooks)
			st.ignoreLayout.Set(ig.BookshelfLayout)
		}
	}
	st.refreshConfigured()
	st.refreshSnapshots()
}

func (st *backupState) refreshConfigured() {
	acct := strings.TrimSpace(st.account.Peek())
	pw := st.password.Peek()
	if pw == "" {
		if sec := st.secrets(); sec != nil {
			pw, _ = sec.Secret(backup.WebDAVPasswordSecretKey)
		}
	}
	st.configured.Set(acct != "" && pw != "")
}

func (st *backupState) isWebDAVConfigured() bool {
	if st.app.cfg.Store == nil {
		return false
	}
	acct, _, _ := st.app.cfg.Store.Setting("web_dav_account")
	pw := ""
	if sec := st.secrets(); sec != nil {
		pw, _ = sec.Secret(backup.WebDAVPasswordSecretKey)
	}
	return strings.TrimSpace(acct) != "" && pw != ""
}

func (st *backupState) clientFromStore() (*backup.WebDAVClient, error) {
	if st.app.cfg.Store == nil {
		return nil, fmt.Errorf("数据库未打开")
	}
	rawURL, _, _ := st.app.cfg.Store.Setting("web_dav_url")
	acct, _, _ := st.app.cfg.Store.Setting("web_dav_account")
	subDir, ok, _ := st.app.cfg.Store.Setting("webDavDir")
	if !ok {
		subDir = backup.DefaultWebDAVSubDir
	}
	dev, _, _ := st.app.cfg.Store.Setting("webDavDeviceName")
	pw := ""
	if sec := st.secrets(); sec != nil {
		pw, _ = sec.Secret(backup.WebDAVPasswordSecretKey)
	}
	cfg := backup.WebDAVConfig{
		URL:        rawURL,
		Account:    acct,
		Password:   pw,
		SubDir:     subDir,
		DeviceName: dev,
	}
	if st.app.cfg.Engine != nil && st.app.cfg.Engine.Net != nil {
		cfg.Dial = st.app.cfg.Engine.Net.Dial
	}
	return backup.NewWebDAVClient(cfg)
}

func (st *backupState) clientFromForm() (*backup.WebDAVClient, error) {
	pw := st.password.Peek()
	cfg := backup.WebDAVConfig{
		URL:        st.url.Peek(),
		Account:    st.account.Peek(),
		Password:   pw,
		SubDir:     st.subDir.Peek(),
		DeviceName: st.deviceName.Peek(),
	}
	if st.app.cfg.Engine != nil && st.app.cfg.Engine.Net != nil {
		cfg.Dial = st.app.cfg.Engine.Net.Dial
	}
	return backup.NewWebDAVClient(cfg)
}

func (st *backupState) ignoreOptions() backup.IgnoreOptions {
	return backup.IgnoreOptions{
		ReadingConfig:   st.ignoreRead.Peek(),
		ThemeMode:       st.ignoreMode.Peek(),
		ThemeConfig:     st.ignoreTheme.Peek(),
		CoverConfig:     st.ignoreCover.Peek(),
		ThreadCount:     st.ignoreThread.Peek(),
		LocalBooks:      st.ignoreLocal.Peek(),
		BookshelfLayout: st.ignoreLayout.Peek(),
	}
}

func (st *backupState) saveIgnoreOptions() {
	if st.app.cfg.Store == nil {
		return
	}
	if b, err := json.Marshal(st.ignoreOptions()); err == nil {
		_ = st.app.cfg.Store.SetSetting(backupIgnoreSettingKey, string(b))
	}
}

func (st *backupState) refreshSnapshots() {
	dir := st.snapshotDir()
	if dir == "" {
		st.snaps.Set(nil)
		return
	}
	snaps, err := backup.ListSnapshots(dir)
	if err != nil {
		st.snaps.Set(nil)
		return
	}
	st.snaps.Set(snaps)
}

func (st *backupState) openScreen() {
	st.loadFromStore()
	if st.app.settingsPage != nil {
		st.app.settingsPage.Set(settingsHome)
	}
	st.app.screen.Set(ScreenBackup)
}

func (st *backupState) startOp(label string) (context.Context, uint64) {
	if st.cancelFn != nil {
		st.cancelFn()
	}
	st.runID++
	run := st.runID
	ctx, cancel := context.WithCancel(context.Background())
	st.cancelFn = cancel
	st.busy.Set(true)
	st.busyText.Set(label)
	return ctx, run
}

func (st *backupState) finishOp(run uint64) {
	if run != st.runID {
		return
	}
	st.cancelFn = nil
	st.busy.Set(false)
	st.busyText.Set("")
}

func (st *backupState) cancelOp() {
	if st.cancelFn != nil {
		st.cancelFn()
		st.cancelFn = nil
	}
	st.runID++
	st.busy.Set(false)
	st.busyText.Set("")
	st.status.Set("已取消操作")
	st.statusOK.Set(false)
}

func (st *backupState) saveAndTest() {
	if st.busy.Peek() {
		return
	}
	rawURL := strings.TrimSpace(st.url.Peek())
	if rawURL == "" {
		rawURL = backup.DefaultWebDAVURL
		st.url.Set(rawURL)
	}
	normURL, err := backup.NormalizeWebDAVURL(rawURL)
	if err != nil {
		st.status.Set(err.Error())
		st.statusOK.Set(false)
		return
	}
	acct := strings.TrimSpace(st.account.Peek())
	pw := st.password.Peek()
	subDir := strings.TrimSpace(st.subDir.Peek())
	dev := strings.TrimSpace(st.deviceName.Peek())

	st.url.Set(normURL)

	client, err := st.clientFromForm()
	if err != nil {
		st.status.Set(err.Error())
		st.statusOK.Set(false)
		return
	}
	ctx, run := st.startOp("正在测试连接…")
	go func() {
		err := client.EnsureDirs(ctx)
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				// Never wipe saved credentials or overwrite working config on 401/transient error.
				st.status.Set(err.Error() + "（未覆盖已保存的配置）")
				st.statusOK.Set(false)
				return
			}
			if db := st.app.cfg.Store; db != nil {
				_ = db.SetSetting("web_dav_url", normURL)
				_ = db.SetSetting("web_dav_account", acct)
				_ = db.SetSetting("webDavDir", subDir)
				_ = db.SetSetting("webDavDeviceName", dev)
			}
			if sec := st.secrets(); sec != nil && pw != "" {
				if err := sec.SetSecret(backup.WebDAVPasswordSecretKey, pw); err != nil {
					st.status.Set("连接成功，但保存密码到系统凭据库失败：" + err.Error())
					st.statusOK.Set(false)
					return
				}
			}
			st.refreshConfigured()
			st.status.Set("连接成功，已就绪")
			st.statusOK.Set(true)
			st.app.Toast("WebDAV 连接成功", false)
		})
	}()
}

func (st *backupState) clearCredentials() {
	if sec := st.secrets(); sec != nil {
		_ = sec.DeleteSecret(backup.WebDAVPasswordSecretKey)
	}
	st.password.Set("")
	st.refreshConfigured()
	st.status.Set("已清除 WebDAV 凭据")
	st.statusOK.Set(false)
	st.app.Toast("已清除 WebDAV 凭据", false)
}

func (st *backupState) backupToWebDAV() {
	if st.busy.Peek() {
		return
	}
	client, err := st.clientFromStore()
	if err != nil {
		st.status.Set(err.Error())
		st.statusOK.Set(false)
		return
	}
	db := st.app.cfg.Store
	devID := st.app.readDeviceID()
	devName, _, _ := db.Setting("webDavDeviceName")
	fileName := backup.BackupFileName(time.Now(), devName, false)

	ctx, run := st.startOp("备份中…")
	go func() {
		data, err := backup.Build(db, backup.BuildOptions{DeviceID: devID})
		if err == nil {
			err = client.EnsureDirs(ctx)
		}
		if err == nil {
			err = client.UploadBackup(ctx, fileName, data)
		}
		if err == nil {
			_ = db.SetSetting("lastBackup", strconv.FormatInt(time.Now().UnixMilli(), 10))
		}
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			msg := "已备份到 WebDAV：" + fileName
			st.status.Set(msg)
			st.statusOK.Set(true)
			st.app.Toast(msg, false)
		})
	}()
}

func (st *backupState) openWebDAVRestoreList() {
	if st.busy.Peek() {
		return
	}
	client, err := st.clientFromStore()
	if err != nil {
		st.status.Set(err.Error())
		st.statusOK.Set(false)
		return
	}
	ctx, run := st.startOp("正在读取备份列表…")
	go func() {
		files, err := client.ListBackups(ctx)
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			if len(files) == 0 {
				st.status.Set("WebDAV 目录中还没有找到备份文件")
				st.statusOK.Set(false)
				return
			}
			st.list.Set(files)
			st.listOpen.Set(true)
			if strings.Contains(strings.ToLower(st.url.Peek()), "jianguoyun") && len(files) > 700 {
				st.app.Toast("坚果云备份文件较多，建议清理旧备份", true)
			}
		})
	}()
}

func (st *backupState) selectRemoteBackup(f backup.RemoteFile) {
	st.listOpen.Set(false)
	client, err := st.clientFromStore()
	if err != nil {
		st.status.Set(err.Error())
		st.statusOK.Set(false)
		return
	}
	ctx, run := st.startOp("正在下载并校验备份…")
	go func() {
		data, err := client.DownloadBackup(ctx, f.Name)
		var parsed *backup.Backup
		if err == nil {
			parsed, err = backup.Parse(data)
		}
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			st.showConfirm("WebDAV："+f.Name, parsed, false)
		})
	}()
}

func (st *backupState) backupToLocalFile() {
	if st.busy.Peek() {
		return
	}
	db := st.app.cfg.Store
	devID := st.app.readDeviceID()
	devName, _, _ := db.Setting("webDavDeviceName")
	fileName := backup.BackupFileName(time.Now(), devName, st.onlyLatest.Peek())

	_, run := st.startOp("正在打包备份…")
	go func() {
		data, err := backup.Build(db, backup.BuildOptions{DeviceID: devID})
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			if st.app.cfg.SaveFile == nil {
				st.status.Set("当前环境不支持保存文件")
				st.statusOK.Set(false)
				return
			}
			saved, saveErr := st.app.cfg.SaveFile(fileName, data)
			if saveErr != nil {
				st.status.Set("保存备份失败：" + saveErr.Error())
				st.statusOK.Set(false)
				return
			}
			if saved == "" {
				return
			}
			st.status.Set("已保存到本地文件：" + filepath.Base(saved))
			st.statusOK.Set(true)
			st.app.Toast("本地备份保存成功", false)
		})
	}()
}

func (st *backupState) restoreFromLocalFile() {
	if st.busy.Peek() {
		return
	}
	if st.app.cfg.PickFiles == nil {
		st.status.Set("当前环境不支持选择文件")
		st.statusOK.Set(false)
		return
	}
	paths, err := st.app.cfg.PickFiles("选择 Legado 备份文件", []string{".zip"})
	if err != nil {
		st.status.Set("选择文件失败：" + err.Error())
		st.statusOK.Set(false)
		return
	}
	if len(paths) == 0 {
		return
	}
	path := paths[0]
	_, run := st.startOp("正在校验备份文件…")
	go func() {
		data, err := os.ReadFile(path)
		var parsed *backup.Backup
		if err == nil {
			parsed, err = backup.Parse(data)
		}
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			st.showConfirm("本地文件："+filepath.Base(path), parsed, false)
		})
	}()
}

func (st *backupState) selectSnapshot(snap backup.SnapshotInfo) {
	st.snapOpen.Set(false)
	_, run := st.startOp("正在读取快照…")
	go func() {
		data, err := os.ReadFile(snap.Path)
		var parsed *backup.Backup
		if err == nil {
			parsed, err = backup.Parse(data)
		}
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			st.showConfirm("本机快照："+snap.Name, parsed, true)
		})
	}()
}

func (st *backupState) showConfirm(source string, parsed *backup.Backup, exact bool) {
	st.confirmData = parsed
	st.confirmExact.Set(exact)
	st.confirmSource.Set(source)
	st.confirmSum.Set(parsed.Summary())
	st.confirmOpen.Set(true)
}

func (st *backupState) cancelConfirm() {
	st.confirmOpen.Set(false)
	st.confirmData = nil
}

func (st *backupState) confirmRestore() {
	parsed := st.confirmData
	st.confirmOpen.Set(false)
	st.confirmData = nil
	if parsed == nil || st.app.cfg.Store == nil {
		return
	}
	opts := backup.RestoreOptions{
		DeviceID:     st.app.readDeviceID(),
		SnapshotDir:  st.snapshotDir(),
		MaxSnapshots: 5,
		Secrets:      st.secrets(),
		Ignore:       st.ignoreOptions(),
		Exact:        st.confirmExact.Peek(),
	}
	_, run := st.startOp("正在恢复数据…")
	go func() {
		_, err := backup.Restore(st.app.cfg.Store, parsed, opts)
		st.app.post(func() {
			defer st.finishOp(run)
			if run != st.runID {
				return
			}
			if err != nil {
				st.status.Set(err.Error())
				st.statusOK.Set(false)
				return
			}
			st.reloadAfterRestore()
			st.status.Set("恢复完成")
			st.statusOK.Set(true)
			st.app.Toast("恢复完成", false)
		})
	}()
}

func (st *backupState) reloadAfterRestore() {
	a := st.app
	a.applyPrefs(loadPrefs(a.cfg.Store), false)
	if a.cfg.Store != nil {
		_ = a.cfg.Store.EnsureDefaultBookGroups()
	}
	a.reloadBookGroups()
	a.reloadShelf()
	sort := loadSourceSort(a.cfg.Store)
	a.sourceManage.sortBy.Set(sort.By)
	a.sourceManage.sortAsc.Set(sort.Asc)
	a.reloadSources()
	a.reloadKeywords()
	a.reloadSearchScope()
	a.reloadReplaceRules()
	a.reloadDictRules()
	if a.txtTocRules != nil {
		a.reloadTxtTocRules()
	}
	if a.readRecords != nil {
		a.readRecords.sortMode.Set(loadReadRecordSort(a.cfg.Store))
		a.readRecords.enabled.Set(readBoolSetting(a.cfg.Store, "enableReadRecord", true))
		a.reloadReadRecords()
	}
	st.loadFromStore()
}

func (st *backupState) checkNewBackupOnLaunch() {
	if !st.autoCheckNew.Peek() || !st.isWebDAVConfigured() {
		return
	}
	client, err := st.clientFromStore()
	if err != nil {
		return
	}
	lastBackupStr, _, _ := st.app.cfg.Store.Setting("lastBackup")
	lastBackupMs, _ := strconv.ParseInt(lastBackupStr, 10, 64)
	lastCheckedStr, _, _ := st.app.cfg.Store.Setting(backupLastCheckKey)
	lastCheckedMs, _ := strconv.ParseInt(lastCheckedStr, 10, 64)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		files, err := client.ListBackups(ctx)
		if err != nil || len(files) == 0 {
			return
		}
		newest := files[0]
		modMs := newest.LastModify.UnixMilli()
		if modMs <= lastBackupMs+60_000 || modMs <= lastCheckedMs {
			return
		}
		st.app.post(func() {
			st.newBackupFile.Set(newest)
			st.newBackupOpen.Set(true)
		})
	}()
}

// dailyBackup starts the automatic backup when a day has passed since the
// last one. Quitting waits for it a little.
func (st *backupState) dailyBackup(timeout time.Duration) {
	if !st.daily.CompareAndSwap(false, true) {
		return
	}
	st.app.uploads.Add(1)
	go func() {
		defer st.app.uploads.Done()
		defer st.daily.Store(false)
		st.autoDailyBackup(timeout)
	}()
}

func (st *backupState) autoDailyBackup(timeout time.Duration) {
	if !st.isWebDAVConfigured() || st.app.cfg.Store == nil {
		return
	}
	lastStr, _, _ := st.app.cfg.Store.Setting("lastBackup")
	lastMs, _ := strconv.ParseInt(lastStr, 10, 64)
	if time.Since(time.UnixMilli(lastMs)) < 24*time.Hour {
		return
	}
	client, err := st.clientFromStore()
	if err != nil {
		return
	}
	db := st.app.cfg.Store
	devID := st.app.readDeviceID()
	devName, _, _ := db.Setting("webDavDeviceName")
	fileName := backup.BackupFileName(time.Now(), devName, false)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := client.EnsureDirs(ctx); err != nil {
		return
	}
	files, err := client.ListBackups(ctx)
	if err != nil {
		return
	}
	for _, f := range files {
		if f.Name == fileName {
			return
		}
	}
	data, err := backup.Build(db, backup.BuildOptions{DeviceID: devID})
	if err != nil {
		return
	}
	if err := client.UploadBackup(ctx, fileName, data); err == nil {
		_ = db.SetSetting("lastBackup", strconv.FormatInt(time.Now().UnixMilli(), 10))
	}
}

func (st *backupState) settingsCard() {
	myui.Column().Style(
		s.Width(s.Fill),
		s.MaxWidth(720),
		s.Margin(0, s.AutoMargin),
		s.Padding(16),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(12),
		s.Gap(10),
	).Children(func() {
		myui.Text("备份与同步").Style(s.FontSize(16), s.FontWeight(s.Semibold))
		myui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
			myui.Text(func() string {
				if st.configured.Get() {
					return "WebDAV 已配置 · " + st.account.Get()
				}
				return "WebDAV 未配置 · 支持备份恢复与阅读进度同步"
			}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
			myui.Button("备份与恢复").Label("打开备份与恢复").OnClick(func() {
				st.openScreen()
			})
		})
	})
}

func (st *backupState) screenView() {
	closeScreen := func() {
		if st.app.settingsPage != nil {
			st.app.settingsPage.Set(settingsHome)
		}
		st.app.screen.Set(ScreenMain)
	}
	myui.Shortcut(0, myui.KeyEscape, closeScreen)
	myui.Shortcut(0, myui.KeyBack, closeScreen)
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Header
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
			s.Gap(12),
			s.Align(s.Center),
		).Children(func() {
			kit.Button("返回", kit.Outline, kit.SM, closeScreen).Label("返回设置")
			myui.Text("备份与恢复").Style(s.FontSize(18), s.FontWeight(s.Bold))
		})

		myui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
			// WebDAV config card
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(10),
			).Children(func() {
				myui.Text("WebDAV 配置").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.TextInput(st.url).Placeholder("https://dav.jianguoyun.com/dav/").Label("WebDAV 服务器地址").Style(s.Width(s.Fill))
				myui.TextInput(st.account).Placeholder("账号 / 邮箱").Label("WebDAV 账号").Style(s.Width(s.Fill))
				myui.TextInput(st.password).Password(true).Placeholder("应用专用密码").Label("WebDAV 密码").Style(s.Width(s.Fill))
				myui.TextInput(st.subDir).Placeholder("legado").Label("WebDAV 子目录").Style(s.Width(s.Fill))
				myui.TextInput(st.deviceName).Placeholder("设备名称（可留空）").Label("设备名称").Style(s.Width(s.Fill))
				if st.app.cfg.SecretsNote != nil {
					if note := st.app.cfg.SecretsNote(); note != "" {
						myui.Text("密码安全："+note).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					}
				}
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					myui.PrimaryButton("保存并测试连接").Disabled(st.busy).OnClick(func() {
						st.saveAndTest()
					})
					myui.Button("清除凭据").Disabled(st.busy).OnClick(func() {
						st.clearCredentials()
					})
				})
				myui.Show(func() bool { return st.status.Get() != "" }, func() {
					myui.Text(st.status).Style(s.FontSize(13), s.Dynamic(func() s.Attr {
						if st.statusOK.Get() {
							return s.TextColor(s.Palette.Accent)
						}
						return s.TextColor(s.Palette.Danger)
					}))
				})
			})

			// Backup & restore actions card
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(10),
			).Children(func() {
				myui.Text("备份与恢复操作").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					myui.PrimaryButton(func() string {
						if st.busy.Get() && st.busyText.Get() != "" {
							return st.busyText.Get()
						}
						return "备份到 WebDAV"
					}).Label("备份到 WebDAV").Disabled(st.busy).OnClick(func() {
						st.backupToWebDAV()
					})
					myui.Button("从 WebDAV 恢复").Disabled(st.busy).OnClick(func() {
						st.openWebDAVRestoreList()
					})
					myui.Show(st.busy, func() {
						myui.Button("取消").Label("取消备份操作").OnClick(func() {
							st.cancelOp()
						})
					})
				})
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					myui.Button("备份到本地文件").Disabled(st.busy).OnClick(func() {
						st.backupToLocalFile()
					})
					myui.Button("从本地文件恢复").Disabled(st.busy).OnClick(func() {
						st.restoreFromLocalFile()
					})
					myui.Show(func() bool { return len(st.snaps.Get()) > 0 }, func() {
						myui.Button("恢复本机快照").Disabled(st.busy).OnClick(func() {
							st.refreshSnapshots()
							st.snapOpen.Set(true)
						})
					})
				})
			})

			// Sync & backup options card
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(10),
			).Children(func() {
				myui.Text("同步与选项").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.Switch(st.syncProgress, "同步阅读进度").OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting("syncBookProgress", strconv.FormatBool(st.syncProgress.Peek()))
					}
				})
				myui.Switch(st.syncProgressPlus, "同步增强（双向询问）").OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting("syncBookProgressPlus", strconv.FormatBool(st.syncProgressPlus.Peek()))
					}
				})
				myui.Switch(st.autoCheckNew, "启动检查新备份").OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting("autoCheckNewBackup", strconv.FormatBool(st.autoCheckNew.Peek()))
					}
				})
				myui.Switch(st.onlyLatest, "本地仅保留最新文件名（backup.zip）").OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting("onlyLatestBackup", strconv.FormatBool(st.onlyLatest.Peek()))
					}
				})
				myui.Button("恢复忽略项").OnClick(func() {
					st.ignoreOpen.Set(true)
				})
			})
		})
	})
}

func (st *backupState) dialogs() {
	// Remote backups picker dialog
	keyboardDialog(st.listOpen, func(panel myui.Element) {
		panel.Style(s.Width(360), s.MaxWidth(520), s.Padding(16), s.Gap(10))
		myui.Text("选择 WebDAV 备份").Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Gap(8)).Children(func() {
			myui.Dynamic(func() {
				for _, f := range st.list.Get() {
					item := f
					meta := formatBackupMeta(item)
					myui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						myui.Button(item.Name).Label(item.Name).OnClick(func() {
							st.selectRemoteBackup(item)
						}).Style(s.Width(s.Fill))
						if meta != "" {
							myui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
						}
					})
				}
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			myui.Button("关闭").OnClick(func() { st.listOpen.Set(false) })
		})
	})

	// Local snapshots picker dialog
	keyboardDialog(st.snapOpen, func(panel myui.Element) {
		panel.Style(s.Width(360), s.MaxWidth(520), s.Padding(16), s.Gap(10))
		myui.Text("选择本机快照").Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Gap(8)).Children(func() {
			myui.Dynamic(func() {
				for _, snap := range st.snaps.Get() {
					item := snap
					myui.Button(item.Name).Label(item.Name).OnClick(func() {
						st.selectSnapshot(item)
					}).Style(s.Width(s.Fill))
				}
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			myui.Button("关闭").OnClick(func() { st.snapOpen.Set(false) })
		})
	})

	// Restore preview confirmation dialog
	keyboardDialog(st.confirmOpen, func(panel myui.Element) {
		panel.Style(s.Width(360), s.MaxWidth(520), s.Padding(16), s.Gap(10))
		myui.Text("确认恢复备份").Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Text(st.confirmSource).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Text(func() string {
			sum := st.confirmSum.Get()
			return fmt.Sprintf("书架 %d 本 · 书源 %d 个 · 替换规则 %d 条 · 书签 %d 个 · 阅读记录 %d 条 · 字典规则 %d 条 · TXT 目录规则 %d 条",
				sum.Books, sum.Sources, sum.ReplaceRules, sum.Bookmarks, sum.ReadRecords, sum.DictRules, sum.TxtTocRules)
		}).Style(s.FontSize(13))
		myui.Text(func() string {
			if st.confirmExact.Get() {
				return "书架、书源、规则、书签、阅读记录和设置都会回到快照当时的样子，之后新增的内容会被移除。"
			}
			return "当前忽略项：" + st.activeIgnoreLabel()
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Text(func() string {
			if st.confirmExact.Get() {
				return "操作前会先为现在的数据再留一份快照。"
			}
			return "恢复前会自动在本地留存一份安全快照；备份里没有的内容会保留。"
		}).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("取消").OnClick(func() { st.cancelConfirm() })
			myui.PrimaryButton("确认恢复").OnClick(func() { st.confirmRestore() })
		})
	})

	// Restore ignore options dialog
	keyboardDialog(st.ignoreOpen, func(panel myui.Element) {
		panel.Style(s.Width(340), s.MaxWidth(480), s.Padding(16), s.Gap(10))
		myui.Text("恢复忽略项").Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Checkbox(st.ignoreRead, "忽略阅读配置")
		myui.Checkbox(st.ignoreMode, "忽略主题模式")
		myui.Checkbox(st.ignoreTheme, "忽略主题配置")
		myui.Checkbox(st.ignoreCover, "忽略封面配置")
		myui.Checkbox(st.ignoreThread, "忽略下载线程数")
		myui.Checkbox(st.ignoreLocal, "忽略本地书籍")
		myui.Checkbox(st.ignoreLayout, "忽略书架布局")
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.PrimaryButton("确定").OnClick(func() {
				st.saveIgnoreOptions()
				st.ignoreOpen.Set(false)
			})
		})
	})

	// Launch new-backup notification dialog
	keyboardDialog(st.newBackupOpen, func(panel myui.Element) {
		panel.Style(s.Width(340), s.MaxWidth(480), s.Padding(16), s.Gap(10))
		myui.Text("发现新的云端备份").Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Text(func() string {
			f := st.newBackupFile.Get()
			return fmt.Sprintf("检测到较新备份：%s（%s），是否下载并预览恢复？", f.Name, f.LastModify.Local().Format("2006-01-02 15:04"))
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("忽略").OnClick(func() {
				f := st.newBackupFile.Peek()
				if st.app.cfg.Store != nil {
					_ = st.app.cfg.Store.SetSetting(backupLastCheckKey, strconv.FormatInt(f.LastModify.UnixMilli(), 10))
				}
				st.newBackupOpen.Set(false)
			})
			myui.PrimaryButton("查看并恢复").OnClick(func() {
				f := st.newBackupFile.Peek()
				st.newBackupOpen.Set(false)
				st.selectRemoteBackup(f)
			})
		})
	})
}

func readBoolSetting(db interface {
	Setting(key string) (string, bool, error)
}, key string, fallback bool) bool {
	if db == nil {
		return fallback
	}
	raw, ok, err := db.Setting(key)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(raw)))
	if err != nil {
		return fallback
	}
	return b
}

func formatBackupMeta(f backup.RemoteFile) string {
	var parts []string
	if !f.LastModify.IsZero() {
		parts = append(parts, f.LastModify.Local().Format("2006-01-02 15:04"))
	}
	if f.Size > 0 {
		parts = append(parts, formatFileSize(f.Size))
	}
	return strings.Join(parts, " · ")
}

func formatFileSize(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (st *backupState) activeIgnoreLabel() string {
	var names []string
	if st.ignoreRead.Get() {
		names = append(names, "阅读配置")
	}
	if st.ignoreMode.Get() {
		names = append(names, "主题模式")
	}
	if st.ignoreTheme.Get() {
		names = append(names, "主题配置")
	}
	if st.ignoreCover.Get() {
		names = append(names, "封面配置")
	}
	if st.ignoreThread.Get() {
		names = append(names, "下载线程数")
	}
	if st.ignoreLocal.Get() {
		names = append(names, "本地书籍")
	}
	if st.ignoreLayout.Get() {
		names = append(names, "书架布局")
	}
	if len(names) == 0 {
		return "无"
	}
	return strings.Join(names, "、")
}
