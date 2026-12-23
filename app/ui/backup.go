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
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const (
	backupIgnoreSettingKey = "backup_restore_ignore_v1"
	backupLastCheckKey     = "backup_last_checked_remote_ms"
	backupAutoErrorKey     = "backup_auto_error" // why the last daily backup failed; empty after a good one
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
	status    *myui.Signal[string]
	statusOK  *myui.Signal[bool]
	busy      *myui.Signal[bool]
	busyText  *myui.Signal[string]
	restoring *myui.Signal[bool] // a database restore is writing; cannot cancel
	cancelFn  context.CancelFunc
	runID     uint64
	picking   bool        // a file picker is open on a background goroutine (UI only)
	daily     atomic.Bool // a daily backup is under way
	autoError *myui.Signal[string]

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
		restoring:        myui.NewSignal(false),
		autoError:        myui.NewSignal(""),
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
	if err != nil || h == "localhost" { // what every Android phone answers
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
	if v, ok, _ := db.Setting(model.SettingWebDAVURL); ok && strings.TrimSpace(v) != "" {
		st.url.Set(v)
	}
	if v, ok, _ := db.Setting(model.SettingWebDAVAccount); ok {
		st.account.Set(v)
	}
	if v, ok, _ := db.Setting(model.SettingWebDAVDir); ok {
		st.subDir.Set(v)
	}
	if v, ok, _ := db.Setting(model.SettingWebDAVDeviceName); ok {
		st.deviceName.Set(v)
	}
	if sec := st.secrets(); sec != nil {
		if pw, ok := sec.Secret(backup.WebDAVPasswordSecretKey); ok {
			st.password.Set(pw)
		}
	}
	st.syncProgress.Set(readBoolSetting(db, model.SettingSyncBookProgress, true))
	st.syncProgressPlus.Set(readBoolSetting(db, model.SettingSyncBookProgressPlus, false))
	st.autoCheckNew.Set(readBoolSetting(db, model.SettingAutoCheckNewBackup, true))
	st.onlyLatest.Set(readBoolSetting(db, model.SettingOnlyLatestBackup, true))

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
	autoErr, _, _ := db.Setting(backupAutoErrorKey)
	st.autoError.Set(autoErr)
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
	acct, _, _ := st.app.cfg.Store.Setting(model.SettingWebDAVAccount)
	pw := ""
	if sec := st.secrets(); sec != nil {
		pw, _ = sec.Secret(backup.WebDAVPasswordSecretKey)
	}
	return strings.TrimSpace(acct) != "" && pw != ""
}

func (st *backupState) clientFromStore() (*backup.WebDAVClient, error) {
	if st.app.cfg.Store == nil {
		return nil, fmt.Errorf("%s", locales.BackupErrNoDB())
	}
	rawURL, _, _ := st.app.cfg.Store.Setting(model.SettingWebDAVURL)
	acct, _, _ := st.app.cfg.Store.Setting(model.SettingWebDAVAccount)
	subDir, ok, _ := st.app.cfg.Store.Setting(model.SettingWebDAVDir)
	if !ok {
		subDir = backup.DefaultWebDAVSubDir
	}
	dev, _, _ := st.app.cfg.Store.Setting(model.SettingWebDAVDeviceName)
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

func (st *backupState) setStatus(msg string, ok bool) {
	st.status.Set(msg)
	st.statusOK.Set(ok)
}

func (st *backupState) startOp(label string) (context.Context, uint64) {
	if st.cancelFn != nil && !st.restoring.Peek() {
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

// postOp posts a completion callback for run, dropping it if run was superseded.
func (st *backupState) postOp(run uint64, fn func()) {
	st.app.post(func() {
		defer st.finishOp(run)
		if run != st.runID {
			return
		}
		fn()
	})
}

func (st *backupState) cancelOp() {
	if !st.busy.Peek() || st.restoring.Peek() {
		return
	}
	if st.cancelFn != nil {
		st.cancelFn()
		st.cancelFn = nil
	}
	st.runID++
	st.busy.Set(false)
	st.busyText.Set("")
	st.setStatus(locales.BackupCanceled(), false)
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
		st.setStatus(formatError(err), false)
		return
	}
	acct := strings.TrimSpace(st.account.Peek())
	pw := st.password.Peek()
	subDir := strings.TrimSpace(st.subDir.Peek())
	dev := strings.TrimSpace(st.deviceName.Peek())

	st.url.Set(normURL)

	client, err := st.clientFromForm()
	if err != nil {
		st.setStatus(formatError(err), false)
		return
	}
	ctx, run := st.startOp(locales.BackupTestingConnection())
	go func() {
		err := client.EnsureDirs(ctx)
		st.postOp(run, func() {
			if err != nil {
				// Never wipe saved credentials or overwrite working config on 401/transient error.
				st.setStatus(locales.BackupNotOverwritten(formatError(err)), false)
				return
			}
			if db := st.app.cfg.Store; db != nil {
				_ = db.SetSetting(model.SettingWebDAVURL, normURL)
				_ = db.SetSetting(model.SettingWebDAVAccount, acct)
				_ = db.SetSetting(model.SettingWebDAVDir, subDir)
				_ = db.SetSetting(model.SettingWebDAVDeviceName, dev)
			}
			if sec := st.secrets(); sec != nil && pw != "" {
				if err := sec.SetSecret(backup.WebDAVPasswordSecretKey, pw); err != nil {
					st.setStatus(locales.BackupSavePasswordError(formatError(err)), false)
					return
				}
			}
			st.refreshConfigured()
			st.setStatus(locales.BackupConnectedReady(), true)
			st.app.Toast(locales.BackupConnectedToast(), false)
		})
	}()
}

func (st *backupState) clearCredentials() {
	if sec := st.secrets(); sec != nil {
		_ = sec.DeleteSecret(backup.WebDAVPasswordSecretKey)
	}
	st.password.Set("")
	st.refreshConfigured()
	st.setStatus(locales.BackupCredentialsCleared(), false)
	st.app.Toast(locales.BackupCredentialsCleared(), false)
}

func (st *backupState) backupToWebDAV() {
	if st.busy.Peek() {
		return
	}
	client, err := st.clientFromStore()
	if err != nil {
		st.setStatus(formatError(err), false)
		return
	}
	db := st.app.cfg.Store
	devID := st.app.readDeviceID()
	devName, _, _ := db.Setting(model.SettingWebDAVDeviceName)
	fileName := backup.BackupFileName(time.Now(), devName, false)

	ctx, run := st.startOp(locales.BackupInProgress())
	go func() {
		data, err := backup.Build(db, backup.BuildOptions{DeviceID: devID})
		if err == nil {
			err = client.EnsureDirs(ctx)
		}
		if err == nil {
			err = client.UploadBackup(ctx, fileName, data)
		}
		if err == nil {
			_ = db.SetSetting(model.SettingLastBackup, strconv.FormatInt(time.Now().UnixMilli(), 10))
			st.noteAutoBackup(nil)
		}
		st.app.post(func() {
			defer st.finishOp(run)
			if err == nil {
				// Upload already reached the server even if Cancel raced with it.
				msg := locales.BackupBackedUp(fileName)
				st.setStatus(msg, true)
				st.app.Toast(msg, false)
				return
			}
			if run != st.runID {
				return
			}
			st.setStatus(formatError(err), false)
		})
	}()
}

func (st *backupState) openWebDAVRestoreList() {
	if st.busy.Peek() {
		return
	}
	client, err := st.clientFromStore()
	if err != nil {
		st.setStatus(formatError(err), false)
		return
	}
	ctx, run := st.startOp(locales.BackupLoadingList())
	go func() {
		files, err := client.ListBackups(ctx)
		st.postOp(run, func() {
			if err != nil {
				st.setStatus(formatError(err), false)
				return
			}
			if len(files) == 0 {
				st.setStatus(locales.BackupNoFiles(), false)
				return
			}
			st.list.Set(files)
			st.listOpen.Set(true)
			if strings.Contains(strings.ToLower(st.url.Peek()), "jianguoyun") && len(files) > 700 {
				st.app.Toast(locales.BackupManyFiles(), true)
			}
		})
	}()
}

func (st *backupState) selectRemoteBackup(f backup.RemoteFile) {
	st.listOpen.Set(false)
	client, err := st.clientFromStore()
	if err != nil {
		st.setStatus(formatError(err), false)
		return
	}
	ctx, run := st.startOp(locales.BackupDownloading())
	go func() {
		data, err := client.DownloadBackup(ctx, f.Name)
		var parsed *backup.Backup
		if err == nil {
			parsed, err = backup.Parse(data)
		}
		st.postOp(run, func() {
			if err != nil {
				st.setStatus(formatError(err), false)
				return
			}
			st.showConfirm(locales.BackupSourceWebDAV(f.Name), parsed, false)
		})
	}()
}

func (st *backupState) backupToLocalFile() {
	if st.busy.Peek() {
		return
	}
	db := st.app.cfg.Store
	devID := st.app.readDeviceID()
	devName, _, _ := db.Setting(model.SettingWebDAVDeviceName)
	fileName := backup.BackupFileName(time.Now(), devName, st.onlyLatest.Peek())

	_, run := st.startOp(locales.BackupPackaging())
	go func() {
		data, err := backup.Build(db, backup.BuildOptions{DeviceID: devID})
		st.postOp(run, func() {
			if err != nil {
				st.setStatus(formatError(err), false)
				return
			}
			if st.app.cfg.SaveFile == nil {
				st.setStatus(locales.BackupSaveUnsupported(), false)
				return
			}
			saved, saveErr := st.app.cfg.SaveFile(fileName, data)
			if saveErr != nil {
				st.setStatus(locales.BackupSaveError(formatError(saveErr)), false)
				return
			}
			if saved == "" {
				return
			}
			st.setStatus(locales.BackupSavedLocal(filepath.Base(saved)), true)
			st.app.Toast(locales.BackupSavedLocalToast(), false)
		})
	}()
}

func (st *backupState) restoreFromLocalFile() {
	if st.busy.Peek() || st.picking {
		return
	}
	if st.app.cfg.PickFiles == nil {
		st.setStatus(locales.BackupPickUnsupported(), false)
		return
	}
	st.picking = true
	go func() {
		paths, err := st.app.cfg.PickFiles(locales.BackupPickTitle(), []string{".zip"})
		st.app.post(func() {
			st.picking = false
			if err != nil {
				if !isPickerCancel(err) {
					st.setStatus(locales.BackupPickError(formatError(err)), false)
				}
				return
			}
			if len(paths) == 0 {
				return
			}
			st.validateLocalBackup(paths[0])
		})
	}()
}

func (st *backupState) validateLocalBackup(path string) {
	_, run := st.startOp(locales.BackupValidating())
	go func() {
		data, err := os.ReadFile(path)
		var parsed *backup.Backup
		if err == nil {
			parsed, err = backup.Parse(data)
		}
		st.postOp(run, func() {
			if err != nil {
				st.setStatus(formatError(err), false)
				return
			}
			st.showConfirm(locales.BackupSourceLocal(filepath.Base(path)), parsed, false)
		})
	}()
}

func (st *backupState) selectSnapshot(snap backup.SnapshotInfo) {
	st.snapOpen.Set(false)
	_, run := st.startOp(locales.BackupLoadingSnapshot())
	go func() {
		data, err := os.ReadFile(snap.Path)
		var parsed *backup.Backup
		if err == nil {
			parsed, err = backup.Parse(data)
		}
		st.postOp(run, func() {
			if err != nil {
				st.setStatus(formatError(err), false)
				return
			}
			st.showConfirm(locales.BackupSourceSnapshot(snap.Name), parsed, true)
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
		MaxSnapshots: backup.DefaultMaxSnapshots,
		Secrets:      st.secrets(),
		Ignore:       st.ignoreOptions(),
		Exact:        st.confirmExact.Peek(),
	}
	_, run := st.startOp(locales.BackupRestoring())
	st.restoring.Set(true)
	go func() {
		_, err := backup.Restore(st.app.cfg.Store, parsed, opts)
		st.app.post(func() {
			st.restoring.Set(false)
			defer st.finishOp(run)
			if err != nil {
				if run != st.runID {
					return
				}
				st.setStatus(formatError(err), false)
				return
			}
			// Restore writes without a context: once it succeeds the UI must
			// reload even if another op started or the screen was closed.
			st.reloadAfterRestore()
			st.setStatus(locales.BackupRestored(), true)
			st.app.Toast(locales.BackupRestored(), false)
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
	if a.ruleSubs != nil {
		a.reloadRuleSubs()
	}
	if a.readRecords != nil {
		a.readRecords.sortMode.Set(loadReadRecordSort(a.cfg.Store))
		a.readRecords.enabled.Set(readBoolSetting(a.cfg.Store, model.SettingEnableReadRecord, true))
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
	lastBackupStr, _, _ := st.app.cfg.Store.Setting(model.SettingLastBackup)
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
	lastStr, _, _ := st.app.cfg.Store.Setting(model.SettingLastBackup)
	lastMs, _ := strconv.ParseInt(lastStr, 10, 64)
	if time.Since(time.UnixMilli(lastMs)) < 24*time.Hour {
		return
	}
	err := st.uploadDailyBackup(timeout)
	st.noteAutoBackup(err)
	if err != nil {
		st.app.Toast(locales.BackupAutoFailed(formatError(err)), true)
	}
}

func (st *backupState) uploadDailyBackup(timeout time.Duration) error {
	client, err := st.clientFromStore()
	if err != nil {
		return err
	}
	db := st.app.cfg.Store
	devID := st.app.readDeviceID()
	devName, _, _ := db.Setting(model.SettingWebDAVDeviceName)
	fileName := backup.BackupFileName(time.Now(), devName, false)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := client.EnsureDirs(ctx); err != nil {
		return err
	}
	files, err := client.ListBackups(ctx)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Name == fileName {
			return nil // today's is there already
		}
	}
	data, err := backup.Build(db, backup.BuildOptions{DeviceID: devID})
	if err != nil {
		return err
	}
	if err := client.UploadBackup(ctx, fileName, data); err != nil {
		return err
	}
	return db.SetSetting(model.SettingLastBackup, strconv.FormatInt(time.Now().UnixMilli(), 10))
}

// noteAutoBackup keeps why the daily backup failed, so that a failure while
// the app closes still shows the next time. nil clears it.
func (st *backupState) noteAutoBackup(err error) {
	msg := ""
	if err != nil {
		msg = formatError(err)
	}
	_ = st.app.cfg.Store.SetSetting(backupAutoErrorKey, msg)
	st.app.post(func() { st.autoError.Set(msg) })
}

// remindAutoBackup tells at launch that the last daily backup failed.
func (st *backupState) remindAutoBackup() {
	if msg := st.autoError.Peek(); msg != "" && st.configured.Peek() {
		st.app.Toast(locales.BackupAutoFailed(msg), true)
	}
}

// autoErrorText shows a failed daily backup until one succeeds.
func (st *backupState) autoErrorText() {
	myui.Show(func() bool { return st.configured.Get() && st.autoError.Get() != "" }, func() {
		myui.Text(func() string { return locales.BackupAutoFailed(st.autoError.Get()) }).
			Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(s.Palette.Danger))
	})
}

func backupCard(title string, children func()) {
	myui.Column().Style(
		s.Width(s.Fill),
		s.MaxWidth(720),
		s.Margin(0, s.AutoMargin),
		s.Padding(16),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(kit.Radius2XL),
		s.Gap(10),
	).Children(func() {
		myui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Semibold))
		children()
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
		subpageHeader(locales.BackupTitle(), nil, locales.SettingsBack(), closeScreen, nil)

		myui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
			backupCard(locales.BackupConfigTitle(), func() {
				myui.Field(locales.BackupURLFieldLabel(), func() {
					textInput(st.url).Placeholder(backup.DefaultWebDAVURL).Style(s.Width(s.Fill))
				})
				myui.Field(locales.BackupAccountFieldLabel(), func() {
					textInput(st.account).Placeholder(locales.BackupAccountPlaceholder()).Style(s.Width(s.Fill))
				})
				myui.Field(locales.BackupPasswordFieldLabel(), func() {
					textInput(st.password).Password(true).Placeholder(locales.BackupPasswordPlaceholder()).Style(s.Width(s.Fill))
				})
				myui.Field(locales.BackupDirFieldLabel(), func() {
					textInput(st.subDir).Placeholder(backup.DefaultWebDAVSubDir).Style(s.Width(s.Fill))
				})
				myui.Field(locales.BackupDeviceFieldLabel(), func() {
					textInput(st.deviceName).Placeholder(locales.BackupDevicePlaceholder()).Style(s.Width(s.Fill))
				})
				if st.app.cfg.SecretsNote != nil {
					if note := st.app.cfg.SecretsNote(); note != "" {
						myui.Text(locales.BackupPasswordNote(note)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					}
				}
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					kit.PlainPrimaryButton(locales.BackupSaveAndTest()).Disabled(st.busy).OnClick(func() {
						st.saveAndTest()
					})
					kit.PlainButton(locales.BackupClearCredentials()).Disabled(st.busy).OnClick(func() {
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

			backupCard(locales.BackupActionsTitle(), func() {
				st.autoErrorText()
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					kit.PlainPrimaryButton(func() string {
						if st.busy.Get() && st.busyText.Get() != "" {
							return st.busyText.Get()
						}
						return locales.BackupToWebDAV()
					}).Label(locales.BackupToWebDAV()).Disabled(st.busy).OnClick(func() {
						st.backupToWebDAV()
					})
					kit.PlainButton(locales.BackupRestoreWebDAV()).Disabled(st.busy).OnClick(func() {
						st.openWebDAVRestoreList()
					})
					myui.Show(func() bool { return st.busy.Get() && !st.restoring.Get() }, func() {
						kit.PlainButton(locales.KitCancel()).Label(locales.BackupCancelOpLabel()).OnClick(func() {
							st.cancelOp()
						})
					})
				})
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					kit.PlainButton(locales.BackupToLocal()).Disabled(st.busy).OnClick(func() {
						st.backupToLocalFile()
					})
					kit.PlainButton(locales.BackupRestoreLocal()).Disabled(st.busy).OnClick(func() {
						st.restoreFromLocalFile()
					})
					myui.Show(func() bool { return len(st.snaps.Get()) > 0 }, func() {
						kit.PlainButton(locales.BackupRestoreSnapshot()).Disabled(st.busy).OnClick(func() {
							st.refreshSnapshots()
							st.snapOpen.Set(true)
						})
					})
				})
			})

			backupCard(locales.BackupOptionsTitle(), func() {
				kit.Switch(st.syncProgress, locales.BackupSyncProgress()).OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting(model.SettingSyncBookProgress, strconv.FormatBool(st.syncProgress.Peek()))
					}
				})
				kit.Switch(st.syncProgressPlus, locales.BackupSyncProgressPlus()).OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting(model.SettingSyncBookProgressPlus, strconv.FormatBool(st.syncProgressPlus.Peek()))
					}
				})
				kit.Switch(st.autoCheckNew, locales.BackupAutoCheckNew()).OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting(model.SettingAutoCheckNewBackup, strconv.FormatBool(st.autoCheckNew.Peek()))
					}
				})
				kit.Switch(st.onlyLatest, locales.BackupOnlyLatest()).OnChange(func() {
					if st.app.cfg.Store != nil {
						_ = st.app.cfg.Store.SetSetting(model.SettingOnlyLatestBackup, strconv.FormatBool(st.onlyLatest.Peek()))
					}
				})
				kit.PlainButton(locales.BackupIgnoreOptions()).OnClick(func() {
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
		myui.Text(locales.BackupPickRemoteTitle()).Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Gap(8)).Children(func() {
			myui.Dynamic(func() {
				for _, f := range st.list.Get() {
					item := f
					meta := formatBackupMeta(item)
					myui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						kit.PlainButton(item.Name).Label(item.Name).OnClick(func() {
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
			kit.PlainButton(locales.BackupClose()).OnClick(func() { st.listOpen.Set(false) })
		})
	})

	// Local snapshots picker dialog
	keyboardDialog(st.snapOpen, func(panel myui.Element) {
		panel.Style(s.Width(360), s.MaxWidth(520), s.Padding(16), s.Gap(10))
		myui.Text(locales.BackupPickSnapshotTitle()).Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Gap(8)).Children(func() {
			myui.Dynamic(func() {
				for _, snap := range st.snaps.Get() {
					item := snap
					kit.PlainButton(item.Name).Label(item.Name).OnClick(func() {
						st.selectSnapshot(item)
					}).Style(s.Width(s.Fill))
				}
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainButton(locales.BackupClose()).OnClick(func() { st.snapOpen.Set(false) })
		})
	})

	// Restore preview confirmation dialog
	keyboardDialog(st.confirmOpen, func(panel myui.Element) {
		panel.Style(s.Width(360), s.MaxWidth(520), s.Padding(16), s.Gap(10))
		myui.Text(locales.BackupConfirmRestoreTitle()).Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Text(st.confirmSource).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Text(func() string {
			sum := st.confirmSum.Get()
			return locales.BackupRestoreSummary(
				sum.Books, sum.Sources, sum.ReplaceRules, sum.Bookmarks, sum.ReadRecords, sum.DictRules, sum.TxtTocRules)
		}).Style(s.FontSize(13))
		myui.Text(func() string {
			if st.confirmExact.Get() {
				return locales.BackupConfirmExactBody()
			}
			return locales.BackupActiveIgnore(st.activeIgnoreLabel())
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Text(func() string {
			if st.confirmExact.Get() {
				return locales.BackupConfirmExactNote()
			}
			return locales.BackupConfirmNote()
		}).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { st.cancelConfirm() })
			kit.PlainPrimaryButton(locales.BackupConfirmRestore()).OnClick(func() { st.confirmRestore() })
		})
	})

	// Restore ignore options dialog
	keyboardDialog(st.ignoreOpen, func(panel myui.Element) {
		panel.Style(s.Width(340), s.MaxWidth(480), s.Padding(16), s.Gap(10))
		myui.Text(locales.BackupIgnoreOptions()).Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Checkbox(st.ignoreRead, locales.BackupIgnoreRead())
		myui.Checkbox(st.ignoreMode, locales.BackupIgnoreMode())
		myui.Checkbox(st.ignoreTheme, locales.BackupIgnoreTheme())
		myui.Checkbox(st.ignoreCover, locales.BackupIgnoreCover())
		myui.Checkbox(st.ignoreThread, locales.BackupIgnoreThread())
		myui.Checkbox(st.ignoreLocal, locales.BackupIgnoreLocal())
		myui.Checkbox(st.ignoreLayout, locales.BackupIgnoreLayout())
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(locales.BackupOK()).OnClick(func() {
				st.saveIgnoreOptions()
				st.ignoreOpen.Set(false)
			})
		})
	})

	// Launch new-backup notification dialog
	keyboardDialog(st.newBackupOpen, func(panel myui.Element) {
		panel.Style(s.Width(340), s.MaxWidth(480), s.Padding(16), s.Gap(10))
		myui.Text(locales.BackupNewBackupTitle()).Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Text(func() string {
			f := st.newBackupFile.Get()
			return locales.BackupNewBackupBody(f.Name, f.LastModify.Local().Format("2006-01-02 15:04"))
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.BackupIgnoreNew()).OnClick(func() {
				f := st.newBackupFile.Peek()
				if st.app.cfg.Store != nil {
					_ = st.app.cfg.Store.SetSetting(backupLastCheckKey, strconv.FormatInt(f.LastModify.UnixMilli(), 10))
				}
				st.newBackupOpen.Set(false)
			})
			kit.PlainPrimaryButton(locales.BackupViewAndRestore()).OnClick(func() {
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
		parts = append(parts, humanBytes(f.Size))
	}
	return strings.Join(parts, " · ")
}

func (st *backupState) activeIgnoreLabel() string {
	var names []string
	if st.ignoreRead.Get() {
		names = append(names, locales.BackupIgnoreNameRead())
	}
	if st.ignoreMode.Get() {
		names = append(names, locales.BackupIgnoreNameMode())
	}
	if st.ignoreTheme.Get() {
		names = append(names, locales.BackupIgnoreNameTheme())
	}
	if st.ignoreCover.Get() {
		names = append(names, locales.BackupIgnoreNameCover())
	}
	if st.ignoreThread.Get() {
		names = append(names, locales.BackupIgnoreNameThread())
	}
	if st.ignoreLocal.Get() {
		names = append(names, locales.BackupIgnoreNameLocal())
	}
	if st.ignoreLayout.Get() {
		names = append(names, locales.BackupIgnoreNameLayout())
	}
	if len(names) == 0 {
		return locales.BackupIgnoreNone()
	}
	return strings.Join(names, locales.BackupIgnoreSeparator())
}
