package ui

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

const (
	extLinkKindAuto     = "auto"
	extLinkKindAddShelf = "addToBookshelf"
	extLinkKindError    = "error"
	extLinkKindUnsup    = "unsupported"
)

type extLinkAction struct {
	Kind            string
	Src             string // inner src= address or content
	RawLink         string // full link as received
	UnsupportedName string
	ErrMsg          string
}

type extLinkState struct {
	confirmOpen *myui.Signal[bool]
	busy        *myui.Signal[bool]
	busyText    *myui.Signal[string]
	kindLabel   *myui.Signal[string]
	address     *myui.Signal[string]
	rawLink     *myui.Signal[string]

	noticeOpen  *myui.Signal[bool]
	noticeTitle *myui.Signal[string]
	noticeText  *myui.Signal[string]

	action  extLinkAction
	busyOp  context.CancelFunc
	busySeq int
}

var bookURLOptionPattern = regexp.MustCompile(`,\s*\{`)

func newExtLinkState() *extLinkState {
	return &extLinkState{
		confirmOpen: myui.NewSignal(false),
		busy:        myui.NewSignal(false),
		busyText:    myui.NewSignal(""),
		kindLabel:   myui.NewSignal(""),
		address:     myui.NewSignal(""),
		rawLink:     myui.NewSignal(""),
		noticeOpen:  myui.NewSignal(false),
		noticeTitle: myui.NewSignal(""),
		noticeText:  myui.NewSignal(""),
	}
}

func (a *App) initExtLinks() {
	a.extLinks = newExtLinkState()
}

// parseExternalURL follows Android's OnLineImportActivity path table. Unlike
// Android it never fetches on its own: callers must confirm first.
func parseExternalURL(raw string) extLinkAction {
	text := strings.TrimSpace(raw)
	u, err := url.Parse(text)
	if err != nil || (!strings.EqualFold(u.Scheme, "legado") && !strings.EqualFold(u.Scheme, "yuedu")) {
		return extLinkAction{Kind: extLinkKindError, RawLink: text, ErrMsg: locales.ExtLinkInvalidLink()}
	}
	src := u.Query().Get("src")
	if src != "" && u.Fragment == "requestWithoutUA" && !strings.HasSuffix(src, importNoUASuffix) {
		src += importNoUASuffix
	}
	act := extLinkAction{RawLink: text, Src: src}
	if src == "" {
		act.Kind = extLinkKindError
		act.ErrMsg = locales.ExtLinkMissingSrc()
		return act
	}

	unsupported := func(name string) extLinkAction {
		return extLinkAction{Kind: extLinkKindUnsup, Src: src, RawLink: text, UnsupportedName: name}
	}
	switch u.Path {
	case "/bookSource":
		act.Kind = importKindBookSource
	case "/rssSource":
		return unsupported(locales.ExtLinkTypeRSS())
	case "/replaceRule":
		act.Kind = importKindReplaceRule
	case "/textTocRule":
		act.Kind = importKindTextTocRule
	case "/httpTTS":
		return unsupported(locales.ExtLinkTypeTTS())
	case "/dictRule":
		act.Kind = importKindDictRule
	case "/theme":
		return unsupported(locales.ExtLinkTypeTheme())
	case "/readConfig":
		return unsupported(locales.ExtLinkTypeReadConfig())
	case "/addToBookshelf":
		act.Kind = extLinkKindAddShelf
	case "/importonline":
		switch u.Hostname() {
		case "booksource":
			act.Kind = importKindBookSource
		case "rsssource":
			return unsupported(locales.ExtLinkTypeRSS())
		case "replace":
			act.Kind = importKindReplaceRule
		default:
			act.Kind = extLinkKindAuto
		}
	default:
		act.Kind = extLinkKindAuto
	}
	return act
}

// detectImportJSONKind follows Android's BaseAssociationViewModel key priority.
// Unsupported kinds (rssSource, theme, httpTTS) are returned as their labels so
// the caller can explain why nothing was imported.
func detectImportJSONKind(body string) (string, error) {
	text := strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	if text == "" {
		return "", errors.New(locales.ExtLinkDetectFailed())
	}
	v, err := jre.ParseJSON(text)
	if err != nil {
		return "", errors.New(locales.ExtLinkDetectFailed())
	}
	var obj *jre.Object
	switch t := v.(type) {
	case *jre.Object:
		obj = t
	case []any:
		if len(t) > 0 {
			obj, _ = t[0].(*jre.Object)
		}
	}
	if obj == nil {
		return "", errors.New(locales.ExtLinkDetectFailed())
	}
	has := func(k string) bool { _, ok := obj.Get(k); return ok }
	switch {
	case has("bookSourceUrl"):
		return importKindBookSource, nil
	case has("sourceUrl"):
		return "rssSource", nil
	case has("pattern"):
		return importKindReplaceRule, nil
	case has("themeName"):
		return "theme", nil
	case has("showRule"):
		return importKindDictRule, nil
	case has("name") && has("rule"):
		return importKindTextTocRule, nil
	case has("name") && has("url"):
		return "httpTTS", nil
	}
	return "", errors.New(locales.ExtLinkDetectFailed())
}

func unsupportedKindLabel(kind string) string {
	switch kind {
	case "rssSource":
		return locales.ExtLinkTypeRSS()
	case "theme":
		return locales.ExtLinkTypeTheme()
	case "httpTTS", "httpTts":
		return locales.ExtLinkTypeTTS()
	case "readConfigZip":
		return locales.ExtLinkTypeZipConfig()
	default:
		return kind
	}
}

func (a *App) openImportPreviewForKind(kind, content string) bool {
	switch kind {
	case importKindBookSource:
		a.openSourceImport(content)
	case importKindReplaceRule:
		a.openReplaceImport(content)
	case importKindDictRule:
		a.openDictImport(content)
	case importKindTextTocRule:
		a.openTxtTocImport(content)
	default:
		return false
	}
	return true
}

// HandleExternalURL is called by OS deep links, tests, or shared links. It is
// safe from any goroutine and always shows a confirmation dialog first.
func (a *App) HandleExternalURL(rawURL string) {
	act := parseExternalURL(rawURL)
	a.post(func() { a.presentExternalAction(act) })
}

func (a *App) presentExternalAction(act extLinkAction) {
	st := a.extLinks
	if st == nil {
		return
	}
	a.cancelExtLinkBusy()
	st.action = act
	switch act.Kind {
	case extLinkKindError:
		a.showExtNotice(locales.ExtLinkInvalidLink(), act.ErrMsg+extLinkAddressSuffix(act))
		return
	case extLinkKindUnsup:
		a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.ExtLinkUnsupportedBody(act.UnsupportedName)+extLinkAddressSuffix(act))
		return
	}
	st.kindLabel.Set(extLinkKindLabel(act.Kind))
	st.address.Set(act.Src)
	st.rawLink.Set(act.RawLink)
	st.busy.Set(false)
	st.confirmOpen.Set(true)
}

func extLinkAddressSuffix(act extLinkAction) string {
	target := act.Src
	if target == "" {
		target = act.RawLink
	}
	if strings.TrimSpace(target) == "" {
		return ""
	}
	return "\n" + locales.ExtLinkAddressLabel(target)
}

func extLinkKindLabel(kind string) string {
	switch kind {
	case importKindBookSource:
		return locales.ExtLinkKindBookSource()
	case importKindReplaceRule:
		return locales.ExtLinkKindReplaceRule()
	case importKindDictRule:
		return locales.ExtLinkKindDictRule()
	case importKindTextTocRule:
		return locales.ExtLinkKindTextTocRule()
	case extLinkKindAddShelf:
		return locales.ExtLinkKindAddShelf()
	default:
		return locales.ExtLinkKindAuto()
	}
}

func (a *App) showExtNotice(title, body string) {
	st := a.extLinks
	if st == nil {
		a.Toast(body, true)
		return
	}
	st.noticeTitle.Set(title)
	st.noticeText.Set(body)
	st.noticeOpen.Set(true)
}

func (a *App) cancelExtLinkBusy() {
	st := a.extLinks
	if st == nil {
		return
	}
	if st.busyOp != nil {
		st.busyOp()
		st.busyOp = nil
	}
	st.busySeq++
	st.busy.Set(false)
}

func (a *App) confirmExternalAction() {
	st := a.extLinks
	if st == nil || st.busy.Peek() {
		return
	}
	act := st.action
	switch act.Kind {
	case importKindBookSource, importKindReplaceRule, importKindDictRule, importKindTextTocRule:
		// The typed preview fetches (after this confirmation) and requires a
		// second confirmation before anything is saved to the database.
		st.confirmOpen.Set(false)
		a.openImportPreviewForKind(act.Kind, act.Src)
	case extLinkKindAuto:
		a.runExtLinkAutoFetch(act)
	case extLinkKindAddShelf:
		a.runExtLinkAddShelf(act)
	}
}

func (a *App) runExtLinkAutoFetch(act extLinkAction) {
	st := a.extLinks
	if st.busyOp != nil {
		st.busyOp()
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.busyOp = cancel
	st.busySeq++
	seq := st.busySeq
	st.busy.Set(true)
	st.busyText.Set(locales.ExtLinkBusyFetch())

	go func() {
		body, kind, errMsg := fetchAutoImportContent(ctx, act.Src)
		a.post(func() {
			if seq != st.busySeq {
				return
			}
			st.busy.Set(false)
			st.busyOp = nil
			if ctx.Err() != nil {
				return
			}
			if errMsg != "" {
				st.confirmOpen.Set(false)
				a.showExtNotice(locales.ExtLinkNoticeTitle(), errMsg+extLinkAddressSuffix(act))
				return
			}
			if kind == "" {
				detected, derr := detectImportJSONKind(body)
				if derr != nil {
					st.confirmOpen.Set(false)
					a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.ExtLinkDetectFailed()+extLinkAddressSuffix(act))
					return
				}
				kind = detected
			}
			if a.openImportPreviewForKind(kind, body) {
				st.confirmOpen.Set(false)
				return
			}
			st.confirmOpen.Set(false)
			a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.ExtLinkUnsupportedBody(unsupportedKindLabel(kind))+extLinkAddressSuffix(act))
		})
	}()
}

// fetchAutoImportContent resolves a src= value (URL, nested link, or inline JSON).
// Unsupported zip/readConfig content returns kind "readConfigZip".
func fetchAutoImportContent(ctx context.Context, raw string) (body, kind, errMsg string) {
	text := strings.TrimSpace(raw)
	for depth := 0; depth < 4; depth++ {
		if isLegadoImportLink(text) {
			_, inner, err := unwrapLegadoImportLink(text)
			if err != nil {
				return "", "", err.Error()
			}
			text = strings.TrimSpace(inner)
			continue
		}
		break
	}
	if isHTTPImportURL(stripImportNoUASuffix(text)) {
		b, ct, err := fetchImportURLMeta(ctx, text)
		if err != nil {
			return "", "", locales.ExtLinkFetchFailed(formatError(err))
		}
		if ct == "application/zip" || ct == "application/octet-stream" {
			return "", "readConfigZip", ""
		}
		return b, "", ""
	}
	return text, "", ""
}

// bookBaseURL matches Android NetworkUtils.getBaseUrl (origin with port).
func bookBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return ""
	}
	sep := strings.Index(s, "://") + 3
	rest := s[sep:]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return s[:sep+i]
	}
	return s
}

// matchBookURLSources follows AddToBookshelfDialog order: UrlOption origin,
// exact origin match among enabled sources, then bookUrlPattern regex.
func matchBookURLSources(st *store.Store, bookURL string) []*model.BookSource {
	if st == nil {
		return nil
	}
	all, err := st.Sources()
	if err != nil {
		return nil
	}
	var out []*model.BookSource
	seen := make(map[string]bool)
	add := func(src *model.BookSource) {
		if src == nil || seen[src.URL] {
			return
		}
		seen[src.URL] = true
		out = append(out, src)
	}

	if loc := bookURLOptionPattern.FindStringIndex(bookURL); loc != nil && loc[1]-1 >= 0 {
		if v, jerr := jre.ParseJSON(bookURL[loc[1]-1:]); jerr == nil {
			if o, ok := v.(*jre.Object); ok {
				origin := jsonStringField(o, "origin")
				if origin == "" {
					origin = jsonStringField(o, "bookSourceUrl")
				}
				if origin != "" {
					if src, serr := st.Source(origin); serr == nil && src != nil {
						add(src)
					}
				}
			}
		}
	}

	base := bookBaseURL(bookURL)
	if base != "" {
		for _, src := range all {
			if src != nil && src.Enabled && src.URL == base {
				add(src)
			}
		}
	}
	for _, src := range all {
		if src == nil || !src.Enabled || strings.TrimSpace(src.BookURLPattern) == "" {
			continue
		}
		re, rerr := regexp.Compile("^(?:" + src.BookURLPattern + ")$")
		if rerr != nil {
			continue
		}
		if re.MatchString(bookURL) {
			add(src)
		}
	}
	return out
}

func (a *App) runExtLinkAddShelf(act extLinkAction) {
	st := a.extLinks
	if st.busyOp != nil {
		st.busyOp()
	}
	if a.cfg.Store == nil || a.cfg.Engine == nil {
		st.confirmOpen.Set(false)
		a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.RuleSubErrNoDB())
		return
	}
	bookURL := strings.TrimSpace(act.Src)
	ctx, cancel := context.WithCancel(context.Background())
	st.busyOp = cancel
	st.busySeq++
	seq := st.busySeq
	st.busy.Set(true)
	st.busyText.Set(locales.ExtLinkBusyBook())

	go func() {
		bookCtx := host.WithSilent(ctx)
		if existing, err := a.cfg.Store.Book(bookURL); err == nil && existing != nil {
			a.post(func() {
				if seq != st.busySeq {
					return
				}
				st.busy.Set(false)
				st.busyOp = nil
				st.confirmOpen.Set(false)
				a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.ExtLinkBookOnShelf(existing.Name))
			})
			return
		}
		if bookBaseURL(bookURL) == "" {
			a.post(func() {
				if seq != st.busySeq {
					return
				}
				st.busy.Set(false)
				st.busyOp = nil
				st.confirmOpen.Set(false)
				a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.ExtLinkBookFailed(locales.ImportNetInvalidURL(bookURL)))
			})
			return
		}
		candidates := matchBookURLSources(a.cfg.Store, bookURL)
		var lastErr error
		for _, src := range candidates {
			if bookCtx.Err() != nil {
				break
			}
			b := &model.Book{URL: bookURL, Origin: src.URL, OriginName: src.Name}
			sctx, scancel := host.WithTimeout(bookCtx, 30*time.Second)
			err := a.cfg.Engine.Info(sctx, src, b, false)
			scancel()
			if err == nil && strings.TrimSpace(b.Name) != "" {
				a.post(func() {
					if seq != st.busySeq {
						return
					}
					st.busy.Set(false)
					st.busyOp = nil
					st.confirmOpen.Set(false)
					b.Group = 0
					// openDetail shows the book info and 加入书架 button; nothing is
					// written to the shelf until the user confirms there.
					a.openDetail(b, false)
				})
				return
			}
			if err != nil {
				lastErr = err
			}
		}
		a.post(func() {
			if seq != st.busySeq {
				return
			}
			st.busy.Set(false)
			st.busyOp = nil
			if ctx.Err() != nil {
				return
			}
			st.confirmOpen.Set(false)
			msg := locales.ExtLinkNoMatchingSource()
			if lastErr != nil {
				msg = formatError(lastErr)
			}
			a.showExtNotice(locales.ExtLinkNoticeTitle(), locales.ExtLinkBookFailed(msg))
		})
	}()
}

// HandleSharedText handles Android ACTION_SEND text (and shared URLs).
func (a *App) HandleSharedText(text string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return
	}
	if isLegadoImportLink(t) {
		a.HandleExternalURL(t)
		return
	}
	if isHTTPImportURL(t) {
		a.post(func() {
			a.presentExternalAction(extLinkAction{Kind: extLinkKindAuto, Src: t, RawLink: t})
		})
		return
	}
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		go func() {
			kind, err := detectImportJSONKind(t)
			a.post(func() {
				if err == nil && a.openImportPreviewForKind(kind, t) {
					return
				}
				a.sharedTextSearch(t)
			})
		}()
		return
	}
	a.post(func() { a.sharedTextSearch(t) })
}

func (a *App) sharedTextSearch(keyword string) {
	a.screen.Set(ScreenMain)
	a.tab.Set(TabSearch)
	a.StartSearch(keyword)
	a.Toast(locales.ExtLinkSharedSearchToast(), false)
}

func (a *App) extLinkDialogs() {
	st := a.extLinks
	if st == nil {
		return
	}

	keyboardDialog(st.confirmOpen, func(panel myui.Element) {
		panel.Label(locales.ExtLinkConfirmTitle()).Style(s.Width(560), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(90)), s.Gap(10))
		myui.Text(locales.ExtLinkConfirmTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string { return locales.ExtLinkActionLabel(st.kindLabel.Get()) }).Style(s.FontSize(13), s.FontWeight(s.Semibold))
		myui.Text(func() string { return locales.ExtLinkAddressLabel(st.address.Get()) }).Style(s.FontSize(12), s.TextColor(s.Palette.Text))
		myui.Show(func() bool { return st.rawLink.Get() != st.address.Get() && st.rawLink.Get() != "" }, func() {
			myui.Text(func() string { return locales.ExtLinkSourceLabel(st.rawLink.Get()) }).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		myui.Text(locales.ExtLinkHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		myui.Show(st.busy, func() {
			myui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Spinner().Style(s.Width(16), s.Height(16))
				myui.Text(st.busyText).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				a.cancelExtLinkBusy()
				st.confirmOpen.Set(false)
			})
			kit.PlainPrimaryButton(locales.ExtLinkConfirmButton()).Label(locales.ExtLinkConfirmLabel()).Disabled(st.busy).OnClick(func() { a.confirmExternalAction() })
		})
	})

	keyboardDialog(st.noticeOpen, func(panel myui.Element) {
		panel.Label(locales.ExtLinkNoticeTitle()).Style(s.Width(480), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(func() string {
			if st.noticeTitle.Get() != "" {
				return st.noticeTitle.Get()
			}
			return locales.ExtLinkNoticeTitle()
		}).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(280)).Children(func() {
			myui.Text(st.noticeText).Style(s.FontSize(13))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainPrimaryButton(locales.ExtLinkOK()).Label(locales.ExtLinkOK()).OnClick(func() { st.noticeOpen.Set(false) })
		})
	})
}
