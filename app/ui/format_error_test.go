package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/core/download"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	corenet "legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
	"legado-mygo/locales"
)

type fakeTimeoutErr struct{}

func (fakeTimeoutErr) Error() string   { return "fake timeout" }
func (fakeTimeoutErr) Timeout() bool   { return true }
func (fakeTimeoutErr) Temporary() bool { return true }

func hasHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r >= 0x4e00 && r <= 0x9fff })
}

func TestFormatErrorInChineseAndEnglish(t *testing.T) {
	type row struct {
		name string
		err  error
		zh   string // expected Chinese output when it differs from err.Error()
	}
	same := func(name string, err error) row { return row{name: name, err: err} }
	rows := []row{
		{name: "nil", err: nil, zh: ""},
		{name: "canceled", err: context.Canceled, zh: "操作已取消"},
		{name: "deadline", err: fmt.Errorf("req: %w", context.DeadlineExceeded), zh: "网络请求超时，请检查网络连接或稍后重试"},

		same("webdav url", backup.ErrWebDAVURL),
		same("webdav not configured", backup.ErrWebDAVNotConfigured),
		same("webdav timeout", backup.ErrWebDAVTimeout),
		same("webdav cert", backup.ErrWebDAVCert),
		same("webdav connect", backup.ErrWebDAVConnect),
		same("progress format", backup.ErrProgressFormat),
		same("invalid backup", backup.ErrInvalidBackup),
		same("backup unzip", backup.ErrBackupUnzip),
		same("backup read", backup.ErrBackupRead),
		same("backup entry too large", backup.ErrBackupEntryTooLarge),
		same("backup too large", backup.ErrBackupTooLarge),
		same("backup abs path", backup.ErrBackupAbsPath),
		same("backup traversal", backup.ErrBackupTraversal),
		same("backup symlink", backup.ErrBackupSymlink),
		same("backup empty", backup.ErrBackupEmpty),
		same("wrong password", backup.ErrWrongPassword),
		same("ciphertext base64", backup.ErrCiphertextBase64),
		same("ciphertext length", backup.ErrCiphertextLength),
		same("webdav file too large", backup.ErrWebDAVFileTooLarge),
		{name: "webdav 401", err: fmt.Errorf("test: %w", &backup.WebDAVStatusError{Code: 401}), zh: (&backup.WebDAVStatusError{Code: 401}).Error()},
		same("webdav 403", &backup.WebDAVStatusError{Code: 403}),
		same("webdav 404", &backup.WebDAVStatusError{Code: 404}),
		same("webdav 409", &backup.WebDAVStatusError{Code: 409}),
		same("webdav 423", &backup.WebDAVStatusError{Code: 423}),
		same("webdav 429", &backup.WebDAVStatusError{Code: 429}),
		same("webdav 503", &backup.WebDAVStatusError{Code: 503}),
		same("webdav 500", &backup.WebDAVStatusError{Code: 500}),

		same("body too large page", &corenet.BodyTooLargeError{Limit: 128 << 20, Page: true}),
		same("body too large bytes", &corenet.BodyTooLargeError{Limit: 4096}),
		same("body too large mb", &corenet.BodyTooLargeError{Limit: 3 << 20}),
		same("bad proxy", corenet.ErrBadProxy),
		same("proxy socks4", corenet.ErrProxySocks4),
		{name: "cert", err: corenet.ErrCertificate, zh: "网站 HTTPS 证书不受信任（已默认拦截，可在详情或书源管理中单独放行）"},

		same("login rejected 400", &source.LoginRejectedError{Code: 400}),
		same("login rejected sentinel", source.ErrLoginRejected),
		{name: "login check wrapped", err: fmt.Errorf("t: %w", &source.LoginCheckError{Err: errors.New("boom")}), zh: "登录检查出错：boom"},
		same("login check inner mapped", &source.LoginCheckError{Err: &source.StatusError{Code: 503}}),
		same("login check non-response", &source.LoginCheckError{}),
		same("login check bare sentinel", source.ErrLoginCheck),
		same("status 500", &source.StatusError{Code: 500}),
		{name: "http status 401", err: &script.HTTPStatusError{Code: 401, URL: "https://a.test/x"}, zh: "网站返回错误 401"},
		same("no search url", source.ErrNoSearchURL),
		same("not logged in", source.ErrNotLoggedIn),
		{name: "unsupported source", err: source.ErrUnsupported, zh: "该书源为音频、图片或下载类型，当前版本不支持"},
		{name: "no chapters", err: source.ErrNoChapters, zh: "未能解析到目录章节，请检查书源规则"},
		{name: "no content", err: source.ErrNoContent, zh: "本章正文为空，可能已失效或需要登录"},

		same("local empty file", local.ErrEmptyFile),
		same("local empty txt", local.ErrEmptyTXT),
		same("local import dir", local.ErrImportDir),
		same("epub no opf", local.ErrEPUBNoOPF),
		same("epub no chapters", local.ErrEPUBNoChapters),
		same("unsupported ext", &local.UnsupportedFormatError{Ext: ".pdf"}),
		same("open txt", &local.OpenFileError{TXT: true, Err: errors.New("disk io")}),
		same("open file", &local.OpenFileError{Err: errors.New("disk io")}),
		same("read txt", &local.ReadFileError{Err: errors.New("disk io")}),
		same("epub open", &local.EPUBError{Op: "open", Err: errors.New("zip bad")}),
		same("epub read opf", &local.EPUBError{Op: "read_opf", Err: errors.New("zip bad")}),
		same("epub parse opf", &local.EPUBError{Op: "parse_opf", Err: errors.New("xml bad")}),
		same("epub entry", &local.EPUBEntryError{Path: "OEBPS/c1.xhtml"}),
		same("mobi drm", local.ErrMOBIDRM),
		same("mobi charset", local.ErrMOBICharset),
		same("mobi compression", local.ErrMOBICompression),
		same("mobi no chapters", local.ErrMOBINoChapters),
		{name: "mobi drm wrapped", err: fmt.Errorf("import: %w", local.ErrMOBIDRM), zh: local.ErrMOBIDRM.Error()},
		same("mobi open", &local.MOBIError{Op: "open", Err: errors.New("bad pdb")}),
		same("mobi chapter", &local.MOBIError{Op: "chapter", Err: errors.New("bad record")}),
		same("mobi image", &local.MOBIError{Op: "image", Err: errors.New("bad image")}),
		same("mobi cover", &local.MOBIError{Op: "cover", Err: errors.New("bad cover")}),
		same("toc rule", &local.TOCRuleError{Err: errors.New("regex bad")}),

		same("duplicate book", store.ErrDuplicateBook),
		same("stale cache", download.ErrStaleCache),
		same("no engine", download.ErrNoEngine),
		same("book removed", download.ErrBookRemoved),
		same("compact error", &download.CompactError{Err: errors.New("db locked")}),
		same("unsafe dir maybe", &download.UnsafeDirError{Dir: "/data", Maybe: true}),
		same("unsafe dir", &download.UnsafeDirError{Dir: "/data"}),

		{name: "conn refused syscall", err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, zh: "无法连接到服务器（请检查网络或确认本地测试服务已启动）"},
		{name: "net unreachable syscall", err: fmt.Errorf("dial: %w", syscall.ENETUNREACH), zh: "无法连接到服务器（请检查网络或确认本地测试服务已启动）"},
		{name: "dns error", err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "x.invalid"}}, zh: "无法连接到服务器（请检查网络或确认本地测试服务已启动）"},
		{name: "net timeout", err: fakeTimeoutErr{}, zh: "网络连接超时，请检查网络状态后重试"},

		same("store nil group", store.ErrNilGroup),
		same("store group name empty", store.ErrGroupNameEmpty),
		same("store group limit", store.ErrGroupLimitReached),
		same("store delete system group", store.ErrDeleteSystemGroup),
		same("store old group name empty", store.ErrOldGroupNameEmpty),
		same("store new group name invalid", store.ErrNewGroupNameInvalid),
		same("store replace rule not found", store.ErrReplaceRuleNotFound),
		same("store txt toc rule not found", store.ErrTxtTocRuleNotFound),

		same("host prompt silent", host.ErrPromptSilent),
		same("host prompt canceled", host.ErrPromptCanceled),
		same("host prompt timeout", host.ErrPromptTimeout),
		same("host unavailable", host.ErrUnavailable),

		same("invalid login address", &source.InvalidLoginAddressError{URL: "://bad"}),
		same("login domain mismatch", source.ErrLoginDomainMismatch),
		same("login human verification", source.ErrLoginHumanVerification),
		same("no cookies kept", source.ErrNoCookiesKept),
		same("save login data failed", &source.SaveLoginDataError{Err: errors.New("keyring locked")}),
		same("explore source empty", source.ErrSourceEmpty),
		same("explore script failed", &source.ExploreScriptError{Err: errors.New("bad script")}),
		same("explore not array", source.ErrExploreNotArray),
		same("book not found search", &source.BookNotFoundError{Name: "Title", Author: "Author"}),

		same("scheme missing", &corenet.SchemeError{URL: "a.test/x", Missing: true}),
		same("scheme wrong", &corenet.SchemeError{URL: "ftp://a.test/x"}),
		same("missing host", corenet.ErrMissingHost),
		same("invalid host", &corenet.InvalidHostError{Host: "bad host"}),
		same("invalid port", &corenet.InvalidPortError{Port: "99999"}),
		same("too many redirects net", &corenet.TooManyRedirectsError{URL: "https://a.test/x"}),

		same("webdav too many redirects", backup.ErrTooManyRedirects),
		same("webdav list parse failed", &backup.WebDAVListError{Err: errors.New("xml bad")}),
		same("database not open", backup.ErrDatabaseNotOpen),
		same("entry parse", &backup.EntryParseError{Entry: "bookshelf.json", Err: errors.New("json bad")}),
		same("entry item parse", &backup.EntryParseError{Entry: "bookGroup.json", Index: 12, Err: errors.New("json bad")}),
	}
	for _, step := range []string{
		backup.RestoreStepSnapshot, backup.RestoreStepRevertSnapshot, backup.RestoreStepBooks,
		backup.RestoreStepSources, backup.RestoreStepReplaceRules, backup.RestoreStepBookmarks,
		backup.RestoreStepRecords, backup.RestoreStepHistory, backup.RestoreStepDictRules,
		backup.RestoreStepTxtTocRules, backup.RestoreStepGroups, backup.RestoreStepPassthrough,
		backup.RestoreStepConfig, backup.RestoreStepPassword,
	} {
		rows = append(rows, same("restore step "+step, &backup.RestoreStepError{Step: step, Name: "extra.json", Err: errors.New("disk full")}))
	}

	han := hasHan
	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			i18n.SetLocaleFunc(func() string { return locale })
			defer i18n.SetLocaleFunc(nil)
			for _, r := range rows {
				t.Run(r.name, func(t *testing.T) {
					got := formatError(r.err)
					if locale == "zh-Hans" {
						want := r.zh
						if want == "" && r.err != nil {
							want = r.err.Error()
						}
						if got != want {
							t.Fatalf("zh formatError(%v) = %q, want %q", r.err, got, want)
						}
						return
					}
					if han(got) {
						t.Fatalf("en formatError(%T) contains Chinese: %q", r.err, got)
					}
					if r.err != nil && got == "" {
						t.Fatalf("en formatError(%T) is empty", r.err)
					}
				})
			}
		})
	}

	// Plain text mentioning connection failures is no longer special-cased.
	plain := errors.New("dial tcp: connection refused")
	i18n.SetLocaleFunc(func() string { return "en" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	if got := formatError(plain); got != plain.Error() {
		t.Fatalf("plain connection text should fall back, got %q", got)
	}
	if formatError(nil) != "" {
		t.Fatal("nil error should format as empty string")
	}
}

func TestWebDAVLoginFailureInEnglish(t *testing.T) {
	dav := testserver.StartWebDAV("alice", "s3cr3t-pass")
	defer dav.Close()
	dav.SetDir("/dav")

	app, _, _, _ := newBackupTestApp(t, nil)
	tt := myui.NewTester(app.View, 1000, 700)
	tt.SetLocale("en")
	defer tt.SetLocale("")
	t.Cleanup(tt.Close)

	en := locales.In("en")
	click(t, tt, en.NavPrefix(en.TabSettings()))
	clickSettingsLabel(t, tt, en.SettingsOpenBackup())
	waitUntil(t, tt, 3*time.Second, "English backup screen", func() bool {
		return tt.HasText(en.BackupSaveAndTest())
	})

	setReplaceField(t, tt, en.BackupURLFieldLabel(), dav.URL+"/dav/")
	setReplaceField(t, tt, en.BackupAccountFieldLabel(), "alice")
	setReplaceField(t, tt, en.BackupPasswordFieldLabel(), "wrong-pass")
	click(t, tt, en.BackupSaveAndTest())

	wantMsg := en.BackupNotOverwritten(en.ErrWebDAVStatus401())
	waitUntil(t, tt, 5*time.Second, "English 401 error", func() bool {
		return tt.HasText(wantMsg)
	})
	if hasHan(wantMsg) {
		t.Fatalf("expected message has Chinese: %q", wantMsg)
	}
	if pw, ok := app.cfg.Engine.Host.Secrets.Secret("webdav_password"); ok && pw == "wrong-pass" {
		t.Fatal("401 failure must not save the rejected password")
	}
	assertCleanTester(t, tt)
}
