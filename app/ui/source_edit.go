package ui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type sourceEditFieldSpec struct {
	key   string
	label string
	area  bool
	min   int
	max   int
}

type sourceEditState struct {
	tab            *myui.Signal[int]
	typeSig        *myui.Signal[string]
	enabled        *myui.Signal[bool]
	enabledExplore *myui.Signal[bool]
	cookies        *myui.Signal[bool]
	str            map[string]*myui.Signal[string]

	oldURL       string
	returnScreen Screen
	original     *model.BookSource // as last saved, to tell changes
	base         *model.BookSource // has the fields the form does not show

	err         *myui.Signal[string]
	busy        *myui.Signal[bool]
	discardOpen *myui.Signal[bool]
	pasteOpen   *myui.Signal[bool]
	pasteText   *myui.Signal[string]

	readClipboard func() string
	saveRun       uint64
}

func defaultNewSource() *model.BookSource {
	return &model.BookSource{
		Enabled: true, EnabledExplore: true, EnabledCookies: true,
		RespondTime: 180000, Type: 0,
	}
}

func newSourceEditState() *sourceEditState {
	d := &sourceEditState{
		tab:            myui.NewSignal(0),
		typeSig:        myui.NewSignal("0"),
		enabled:        myui.NewSignal(true),
		enabledExplore: myui.NewSignal(true),
		cookies:        myui.NewSignal(true),
		str:            make(map[string]*myui.Signal[string]),
		err:            myui.NewSignal(""),
		busy:           myui.NewSignal(false),
		discardOpen:    myui.NewSignal(false),
		pasteOpen:      myui.NewSignal(false),
		pasteText:      myui.NewSignal(""),
		original:       defaultNewSource(),
		base:           defaultNewSource(),
		readClipboard:  safeReadClipboard,
	}
	for _, spec := range allSourceEditFields() {
		d.str[spec.key] = myui.NewSignal("")
	}
	return d
}

func safeReadClipboard() (out string) {
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()
	return mygo.Clipboard.ReadText()
}

func areaSpec(key, label string) sourceEditFieldSpec {
	return sourceEditFieldSpec{key: key, label: label, area: true, min: 2, max: 8}
}

func lineSpec(key, label string) sourceEditFieldSpec {
	return sourceEditFieldSpec{key: key, label: label}
}

func allSourceEditFields() []sourceEditFieldSpec {
	out := []sourceEditFieldSpec{}
	for t := 0; t < 6; t++ {
		out = append(out, sourceEditTabFields(t)...)
	}
	return out
}

func listRuleSpecs(prefix string) []sourceEditFieldSpec {
	return []sourceEditFieldSpec{
		areaSpec(prefix+"bookList", locales.SourceEditFBookList()),
		areaSpec(prefix+"name", locales.SourceEditFBookName()),
		areaSpec(prefix+"author", locales.SourceEditFAuthor()),
		areaSpec(prefix+"kind", locales.SourceEditFKind()),
		areaSpec(prefix+"wordCount", locales.SourceEditFWordCount()),
		areaSpec(prefix+"lastChapter", locales.SourceEditFLastChapter()),
		areaSpec(prefix+"intro", locales.SourceEditFIntro()),
		areaSpec(prefix+"coverUrl", locales.SourceEditFCoverURL()),
		areaSpec(prefix+"bookUrl", locales.SourceEditFBookURL()),
	}
}

func sourceEditTabFields(tab int) []sourceEditFieldSpec {
	switch tab {
	case 0:
		return []sourceEditFieldSpec{
			lineSpec("url", locales.SourceEditFURL()),
			lineSpec("name", locales.SourceEditFName()),
			lineSpec("group", locales.SourceEditFGroup()),
			areaSpec("comment", locales.SourceEditFComment()),
			areaSpec("loginUrl", locales.SourceEditFLoginURL()),
			areaSpec("loginUi", locales.SourceEditFLoginUI()),
			areaSpec("loginCheckJs", locales.SourceEditFLoginCheckJS()),
			areaSpec("coverDecodeJs", locales.SourceEditFCoverDecodeJS()),
			areaSpec("bookUrlPattern", locales.SourceEditFBookURLPattern()),
			areaSpec("header", locales.SourceEditFHeader()),
			areaSpec("variableComment", locales.SourceEditFVariableComment()),
			lineSpec("concurrentRate", locales.SourceEditFConcurrentRate()),
			{key: "jsLib", label: "jsLib", area: true, min: 6, max: 16},
		}
	case 1:
		return append([]sourceEditFieldSpec{
			areaSpec("searchUrl", locales.SourceEditFSearchURL()),
			lineSpec("checkKeyWord", locales.SourceEditFCheckKeyword()),
		}, listRuleSpecs("s.")...)
	case 2:
		return append([]sourceEditFieldSpec{
			areaSpec("exploreUrl", locales.SourceEditFExploreURL()),
		}, listRuleSpecs("e.")...)
	case 3:
		return []sourceEditFieldSpec{
			areaSpec("init", locales.SourceEditFInit()),
			areaSpec("i.name", locales.SourceEditFBookName()),
			areaSpec("i.author", locales.SourceEditFAuthor()),
			areaSpec("i.kind", locales.SourceEditFKind()),
			areaSpec("i.wordCount", locales.SourceEditFWordCount()),
			areaSpec("i.lastChapter", locales.SourceEditFLastChapter()),
			areaSpec("i.intro", locales.SourceEditFIntro()),
			areaSpec("i.coverUrl", locales.SourceEditFCoverURL()),
			areaSpec("tocUrl", locales.SourceEditFTocURL()),
			lineSpec("canReName", locales.SourceEditFCanReName()),
			areaSpec("downloadUrls", locales.SourceEditFDownloadURLs()),
		}
	case 4:
		return []sourceEditFieldSpec{
			areaSpec("preUpdateJs", locales.SourceEditFPreUpdateJS()),
			areaSpec("chapterList", locales.SourceEditFChapterList()),
			areaSpec("chapterName", locales.SourceEditFChapterName()),
			areaSpec("chapterUrl", locales.SourceEditFChapterURL()),
			areaSpec("formatJs", locales.SourceEditFFormatJS()),
			lineSpec("isVolume", locales.SourceEditFIsVolume()),
			lineSpec("updateTime", locales.SourceEditFUpdateTime()),
			lineSpec("isVip", locales.SourceEditFIsVip()),
			lineSpec("isPay", locales.SourceEditFIsPay()),
			areaSpec("nextTocUrl", locales.SourceEditFNextTocURL()),
		}
	default:
		return []sourceEditFieldSpec{
			areaSpec("content", locales.SourceEditFContent()),
			areaSpec("title", locales.SourceEditFTitle()),
			areaSpec("nextContentUrl", locales.SourceEditFNextContentURL()),
			areaSpec("webJs", locales.SourceEditFWebJS()),
			areaSpec("sourceRegex", locales.SourceEditFSourceRegex()),
			areaSpec("replaceRegex", locales.SourceEditFReplaceRegex()),
			lineSpec("imageStyle", locales.SourceEditFImageStyle()),
			areaSpec("imageDecode", locales.SourceEditFImageDecode()),
			areaSpec("payAction", locales.SourceEditFPayAction()),
		}
	}
}

func sourceEditTabs() []string {
	return []string{
		locales.SourceEditTabBase(), locales.SourceEditTabSearch(), locales.SourceEditTabFind(),
		locales.SourceEditTabInfo(), locales.SourceEditTabToc(), locales.SourceEditTabContent(),
	}
}

func cleanRuleValue(v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	return v
}

func typeOptionsFor(t int) []string {
	opts := []string{"0", "1", "2", "3"}
	if t != 0 && t != 1 && t != 2 && t != 3 {
		opts = append(opts, strconv.Itoa(t))
	}
	return opts
}

func sourceTypeLabel(v string) string {
	switch v {
	case "0":
		return locales.SourceEditTypeText()
	case "1":
		return locales.SourceEditTypeAudio()
	case "2":
		return locales.SourceEditTypeImage()
	case "3":
		return locales.SourceEditTypeFile()
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return v
	}
	return locales.SourceEditTypeOther(n)
}

func (d *sourceEditState) applyValues(src *model.BookSource) {
	set := func(key, val string) { d.str[key].Set(val) }
	set("url", src.URL)
	set("name", src.Name)
	set("group", src.Group)
	set("comment", src.Comment)
	set("loginUrl", src.LoginURL)
	set("loginUi", src.LoginUI)
	set("loginCheckJs", src.LoginCheckJS)
	set("coverDecodeJs", src.CoverDecodeJS)
	set("bookUrlPattern", src.BookURLPattern)
	set("header", src.Header)
	set("variableComment", src.VariableComment)
	set("concurrentRate", src.ConcurrentRate)
	set("jsLib", src.JSLib)

	sr := src.SearchRule()
	er := src.ExploreRule()
	ir := src.InfoRule()
	tr := src.TocRule()
	cr := src.ContentRule()

	set("searchUrl", src.SearchURL)
	set("checkKeyWord", sr.CheckKeyword)
	set("s.bookList", sr.BookList)
	set("s.name", sr.Name)
	set("s.author", sr.Author)
	set("s.kind", sr.Kind)
	set("s.wordCount", sr.WordCount)
	set("s.lastChapter", sr.LastChapter)
	set("s.intro", sr.Intro)
	set("s.coverUrl", sr.CoverURL)
	set("s.bookUrl", sr.BookURL)

	set("exploreUrl", src.ExploreURL)
	set("e.bookList", er.BookList)
	set("e.name", er.Name)
	set("e.author", er.Author)
	set("e.kind", er.Kind)
	set("e.wordCount", er.WordCount)
	set("e.lastChapter", er.LastChapter)
	set("e.intro", er.Intro)
	set("e.coverUrl", er.CoverURL)
	set("e.bookUrl", er.BookURL)

	set("init", ir.Init)
	set("i.name", ir.Name)
	set("i.author", ir.Author)
	set("i.kind", ir.Kind)
	set("i.wordCount", ir.WordCount)
	set("i.lastChapter", ir.LastChapter)
	set("i.intro", ir.Intro)
	set("i.coverUrl", ir.CoverURL)
	set("tocUrl", ir.TocURL)
	set("canReName", ir.CanRename)
	set("downloadUrls", ir.DownloadURLs)

	set("preUpdateJs", tr.PreUpdateJS)
	set("chapterList", tr.ChapterList)
	set("chapterName", tr.ChapterName)
	set("chapterUrl", tr.ChapterURL)
	set("formatJs", tr.FormatJS)
	set("isVolume", tr.IsVolume)
	set("updateTime", tr.UpdateTime)
	set("isVip", tr.IsVip)
	set("isPay", tr.IsPay)
	set("nextTocUrl", tr.NextTocURL)

	set("content", cr.Content)
	set("title", cr.Title)
	set("nextContentUrl", cr.NextContentURL)
	set("webJs", cr.WebJS)
	set("sourceRegex", cr.SourceRegex)
	set("replaceRegex", cr.ReplaceRegex)
	set("imageStyle", cr.ImageStyle)
	set("imageDecode", cr.ImageDecode)
	set("payAction", cr.PayAction)

	t := strconv.Itoa(src.Type)
	d.typeSig.Set(t)
	d.enabled.Set(src.Enabled)
	d.enabledExplore.Set(src.EnabledExplore)
	d.cookies.Set(src.EnabledCookies)
}

func (d *sourceEditState) buildSource() *model.BookSource {
	src := d.base.Clone()
	get := func(key string) string { return cleanRuleValue(d.str[key].Peek()) }
	src.URL = strings.TrimSpace(get("url"))
	src.Name = get("name")
	src.Group = get("group")
	src.Comment = get("comment")
	src.LoginURL = get("loginUrl")
	src.LoginUI = get("loginUi")
	src.LoginCheckJS = get("loginCheckJs")
	src.CoverDecodeJS = get("coverDecodeJs")
	src.BookURLPattern = get("bookUrlPattern")
	src.Header = get("header")
	src.VariableComment = get("variableComment")
	src.ConcurrentRate = get("concurrentRate")
	src.JSLib = get("jsLib")
	t, _ := strconv.Atoi(d.typeSig.Peek())
	src.Type = t
	src.Enabled = d.enabled.Peek()
	src.EnabledExplore = d.enabledExplore.Peek()
	src.EnabledCookies = d.cookies.Peek()

	if src.Search == nil {
		src.Search = &model.ListRule{}
	}
	src.SearchURL = get("searchUrl")
	src.Search.CheckKeyword = get("checkKeyWord")
	src.Search.BookList = get("s.bookList")
	src.Search.Name = get("s.name")
	src.Search.Author = get("s.author")
	src.Search.Kind = get("s.kind")
	src.Search.WordCount = get("s.wordCount")
	src.Search.LastChapter = get("s.lastChapter")
	src.Search.Intro = get("s.intro")
	src.Search.CoverURL = get("s.coverUrl")
	src.Search.BookURL = get("s.bookUrl")

	if src.Explore == nil {
		src.Explore = &model.ListRule{}
	}
	src.ExploreURL = get("exploreUrl")
	src.Explore.BookList = get("e.bookList")
	src.Explore.Name = get("e.name")
	src.Explore.Author = get("e.author")
	src.Explore.Kind = get("e.kind")
	src.Explore.WordCount = get("e.wordCount")
	src.Explore.LastChapter = get("e.lastChapter")
	src.Explore.Intro = get("e.intro")
	src.Explore.CoverURL = get("e.coverUrl")
	src.Explore.BookURL = get("e.bookUrl")

	if src.Info == nil {
		src.Info = &model.InfoRule{}
	}
	src.Info.Init = get("init")
	src.Info.Name = get("i.name")
	src.Info.Author = get("i.author")
	src.Info.Kind = get("i.kind")
	src.Info.WordCount = get("i.wordCount")
	src.Info.LastChapter = get("i.lastChapter")
	src.Info.Intro = get("i.intro")
	src.Info.CoverURL = get("i.coverUrl")
	src.Info.TocURL = get("tocUrl")
	src.Info.CanRename = get("canReName")
	src.Info.DownloadURLs = get("downloadUrls")

	if src.Toc == nil {
		src.Toc = &model.TocRule{}
	}
	src.Toc.PreUpdateJS = get("preUpdateJs")
	src.Toc.ChapterList = get("chapterList")
	src.Toc.ChapterName = get("chapterName")
	src.Toc.ChapterURL = get("chapterUrl")
	src.Toc.FormatJS = get("formatJs")
	src.Toc.IsVolume = get("isVolume")
	src.Toc.UpdateTime = get("updateTime")
	src.Toc.IsVip = get("isVip")
	src.Toc.IsPay = get("isPay")
	src.Toc.NextTocURL = get("nextTocUrl")

	if src.Content == nil {
		src.Content = &model.ContentRule{}
	}
	src.Content.Content = get("content")
	src.Content.Title = get("title")
	src.Content.NextContentURL = get("nextContentUrl")
	src.Content.WebJS = get("webJs")
	src.Content.SourceRegex = get("sourceRegex")
	src.Content.ReplaceRegex = get("replaceRegex")
	src.Content.ImageStyle = get("imageStyle")
	src.Content.ImageDecode = get("imageDecode")
	src.Content.PayAction = get("payAction")
	return src
}

func (d *sourceEditState) isDirty() bool {
	if d.original == nil {
		return true
	}
	cur := d.buildSource()
	orig := d.original
	return cur.URL != orig.URL || cur.Name != orig.Name || cur.Group != orig.Group ||
		cur.Type != orig.Type || cur.BookURLPattern != orig.BookURLPattern ||
		cur.Enabled != orig.Enabled || cur.EnabledExplore != orig.EnabledExplore ||
		cur.JSLib != orig.JSLib || cur.EnabledCookies != orig.EnabledCookies ||
		cur.ConcurrentRate != orig.ConcurrentRate || cur.Header != orig.Header ||
		cur.LoginURL != orig.LoginURL || cur.LoginUI != orig.LoginUI ||
		cur.LoginCheckJS != orig.LoginCheckJS || cur.CoverDecodeJS != orig.CoverDecodeJS ||
		cur.Comment != orig.Comment || cur.VariableComment != orig.VariableComment ||
		cur.ExploreURL != orig.ExploreURL || cur.SearchURL != orig.SearchURL ||
		hiddenSourceJSON(cur) != hiddenSourceJSON(orig) ||
		model.RuleJSON(cur.Search) != model.RuleJSON(orig.SearchRule()) ||
		model.RuleJSON(cur.Explore) != model.RuleJSON(orig.ExploreRule()) ||
		model.RuleJSON(cur.Info) != model.RuleJSON(orig.InfoRule()) ||
		model.RuleJSON(cur.Toc) != model.RuleJSON(orig.TocRule()) ||
		model.RuleJSON(cur.Content) != model.RuleJSON(orig.ContentRule())
}

// hiddenSourceJSON is what the source has besides the fields of the form.
func hiddenSourceJSON(src *model.BookSource) string {
	out := ""
	if src.Review != nil {
		out = jre.JSON(src.Review.Value)
	}
	if src.Extra != nil {
		out += "\n" + jre.JSON(src.Extra)
	}
	return out
}

func (a *App) openNewSourceEdit() {
	d := a.sourceEdit
	base := defaultNewSource()
	d.oldURL = ""
	d.original, d.base = base.Clone(), base.Clone()
	d.applyValues(base)
	d.tab.Set(0)
	d.err.Set("")
	d.discardOpen.Set(false)
	d.pasteOpen.Set(false)
	d.returnScreen = a.screen.Peek()
	if d.returnScreen == ScreenSourceEdit {
		d.returnScreen = ScreenMain
	}
	a.screen.Set(ScreenSourceEdit)
	a.refreshSourcesInBackground()
}

func (a *App) openExistingSourceEdit(src *model.BookSource) {
	if src == nil {
		return
	}
	d := a.sourceEdit
	d.oldURL = src.URL
	d.original, d.base = src.Clone(), src.Clone()
	d.applyValues(src)
	d.tab.Set(0)
	d.err.Set("")
	d.discardOpen.Set(false)
	d.pasteOpen.Set(false)
	d.returnScreen = a.screen.Peek()
	if d.returnScreen == ScreenSourceEdit {
		d.returnScreen = ScreenMain
	}
	a.screen.Set(ScreenSourceEdit)
	a.refreshSourcesInBackground()
}

func (a *App) openSourceEditByURL(origin string) {
	if origin == "" || a.cfg.Store == nil {
		return
	}
	go func() {
		src, err := a.cfg.Store.Source(origin)
		a.post(func() {
			if err != nil || src == nil {
				msg := locales.SourceEditSourceMissing()
				a.Toast(msg, true)
				return
			}
			a.openExistingSourceEdit(src)
		})
	}()
}

func (a *App) refreshSourcesInBackground() {
	if a.cfg.Store == nil {
		return
	}
	go func() {
		list, err := a.cfg.Store.Sources()
		if err != nil {
			return
		}
		a.post(func() { a.sources.Set(list) })
	}()
}

func (a *App) closeSourceEdit() {
	d := a.sourceEdit
	d.discardOpen.Set(false)
	d.pasteOpen.Set(false)
	target := d.returnScreen
	if target == ScreenSourceEdit {
		target = ScreenMain
	}
	a.screen.Set(target)
}

func (a *App) requestCloseSourceEdit() {
	if a.sourceEdit.isDirty() {
		a.sourceEdit.discardOpen.Set(true)
	} else {
		a.closeSourceEdit()
	}
}

func (d *sourceEditState) liveDuplicate(a *App) string {
	if a.cfg.Store == nil {
		return ""
	}
	u := strings.TrimSpace(d.str["url"].Get())
	if u == "" {
		return ""
	}
	old := d.oldURL
	for _, src := range a.sources.Get() {
		if src.URL == u && src.URL != old {
			return locales.SourceEditDuplicateURL()
		}
	}
	return ""
}

func (a *App) saveSourceEdit(after func(*model.BookSource)) {
	d := a.sourceEdit
	if a.cfg.Store == nil {
		msg := locales.SourceDBNotReady()
		d.err.Set(msg)
		a.Toast(msg, true)
		return
	}
	if d.busy.Peek() {
		return
	}
	name := strings.TrimSpace(d.str["name"].Peek())
	rawURL := strings.TrimSpace(d.str["url"].Peek())
	if name == "" {
		msg := locales.SourceEditNameRequired()
		d.err.Set(msg)
		a.Toast(msg, true)
		return
	}
	if rawURL == "" {
		msg := locales.SourceEditURLRequired()
		d.err.Set(msg)
		a.Toast(msg, true)
		return
	}
	for _, other := range a.sources.Peek() {
		if other.URL == rawURL && other.URL != d.oldURL {
			msg := locales.SourceEditDuplicateURL()
			d.err.Set(msg)
			a.Toast(msg, true)
			return
		}
	}

	src := d.buildSource()
	dirty := d.isDirty()
	oldURL := d.oldURL
	d.saveRun++
	run := d.saveRun
	d.busy.Set(true)
	d.err.Set("")

	go func() {
		if dirty || oldURL != src.URL {
			src.LastUpdateTime = time.Now().UnixMilli()
		}
		err := a.cfg.Store.SaveEditedSource(src, oldURL)
		if err == nil && a.cfg.Engine != nil {
			_ = a.cfg.Engine.MigrateSourceLogin(oldURL, src.URL)
		}
		var list []*model.BookSource
		if err == nil {
			list, err = a.cfg.Store.Sources()
		}
		a.post(func() {
			if run != d.saveRun {
				return
			}
			d.busy.Set(false)
			if err != nil {
				msg := locales.SourceEditSaveFailed(formatError(err))
				if errors.Is(err, store.ErrSourceURLExists) {
					msg = locales.SourceEditDuplicateURL()
				}
				d.err.Set(msg)
				a.Toast(msg, true)
				return
			}
			a.sources.Set(list)
			d.oldURL = src.URL
			d.original, d.base = src.Clone(), src.Clone()
			d.err.Set("")
			if ds := a.detailSource.Peek(); ds != nil && ds.URL == oldURL {
				a.detailSource.Set(src)
			}
			a.moveOpenBooksToSource(oldURL, src)
			a.Toast(locales.SourceEditSaved(src.Name), false)
			if after != nil && a.screen.Peek() == ScreenSourceEdit {
				after(src)
			}
		})
	}()
}

// moveOpenBooksToSource follows a changed source address in the books the
// shelf, the detail page and the reader hold: the database has moved already.
func (a *App) moveOpenBooksToSource(oldURL string, src *model.BookSource) {
	if oldURL == "" || oldURL == src.URL {
		return
	}
	a.reloadShelf()
	for _, open := range []*myui.Signal[*model.Book]{a.detailBook, a.reader.book} {
		if b := open.Peek(); b != nil && b.Origin == oldURL {
			moved := b.Clone()
			moved.Origin, moved.OriginName = src.URL, src.Name
			open.Set(moved)
		}
	}
}

func (d *sourceEditState) pasteJSON(raw string) (int, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if raw == "" {
		return 0, errors.New(locales.SourceEditPasteEmptyError())
	}
	list, err := model.ParseSources(raw)
	if err != nil || len(list) == 0 {
		if err == nil {
			err = errors.New(locales.SourceNoValid())
		}
		return 0, fmt.Errorf("%s", locales.SourceEditPasteBadFormat(formatError(err)))
	}
	d.base = list[0].Clone()
	d.applyValues(list[0])
	d.err.Set("")
	return len(list), nil
}

func (a *App) pasteSourceIntoEditor() {
	d := a.sourceEdit
	raw := d.readClipboard()
	if strings.TrimSpace(raw) == "" {
		d.pasteText.Set("")
		d.pasteOpen.Set(true)
		return
	}
	n, err := d.pasteJSON(raw)
	if err != nil {
		a.Toast(err.Error(), true)
		d.pasteText.Set(raw)
		d.pasteOpen.Set(true)
		return
	}
	if n > 1 {
		a.Toast(locales.SourceEditPastedFirst(n), false)
	} else {
		a.Toast(locales.SourceEditPasted(), false)
	}
}

func (a *App) sourceEditCanLogin() bool {
	t, _ := strconv.Atoi(a.sourceEdit.typeSig.Peek())
	draft := &model.BookSource{Type: t, LoginURL: a.sourceEdit.str["loginUrl"].Peek(), LoginUI: a.sourceEdit.str["loginUi"].Peek()}
	return source.LoginKindOf(draft) != source.LoginNone
}

func (a *App) sourceEditView() {
	d := a.sourceEdit
	myui.Shortcut(0, myui.KeyEscape, a.requestCloseSourceEdit)
	myui.Shortcut(0, myui.KeyBack, a.requestCloseSourceEdit)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(func() string {
			if d.oldURL == "" {
				return locales.SourceEditNewTitle()
			}
			return locales.SourceEditTitle()
		}, nil, locales.SourceEditBackLabel(), a.requestCloseSourceEdit, func() {
			kit.Button(locales.SourceSave(), kit.Primary, kit.SM, func() {
				a.saveSourceEdit(func(*model.BookSource) { a.closeSourceEdit() })
			}).Label(locales.SourceEditSaveButtonLabel()).Disabled(d.busy)
			overflowMenu(locales.SourceEditMoreOptions(), func(menu *myui.Menu) {
				menu.Item(locales.SourceEditCopy()).OnClick(func() {
					src := d.buildSource()
					if a.cfg.Clipboard != nil {
						a.cfg.Clipboard(src.JSON())
					} else {
						mygo.Clipboard.WriteText(src.JSON())
					}
					a.Toast(locales.SourceEditCopied(), false)
				})
				menu.Item(locales.SourceEditPaste()).OnClick(func() { a.pasteSourceIntoEditor() })
				menu.Item(locales.SourceEditPasteManual()).OnClick(func() {
					d.pasteText.Set("")
					d.pasteOpen.Set(true)
				})
				menu.Separator()
				menu.Item(locales.SourceEditSaveAndDebug()).Disabled(d.busy.Peek() || a.sourceDebug.busy.Peek()).OnClick(func() {
					a.saveSourceEdit(func(src *model.BookSource) { a.openSourceDebug(src) })
				})
				menu.Item(locales.SourceLoginAction()).Disabled(d.busy.Peek()).OnClick(func() {
					if !a.sourceEditCanLogin() {
						a.Toast(locales.SourceEditNoLogin(), false)
						return
					}
					a.saveSourceEdit(func(src *model.BookSource) { a.startLogin(src, nil) })
				})
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4), s.NoShrink(true), s.Padding(4, 12, 8, 12)).Children(func() {
			for i, label := range sourceEditTabs() {
				idx, text := i, label
				myui.ButtonBase().Label(text).Role(myui.RoleTab).
					Checked(func() bool { return d.tab.Get() == idx }).
					OnClick(func() { d.tab.Set(idx) }).
					Style(
						s.Padding(6, 12), s.Radius(kit.RadiusPill),
						s.TextColor(s.Palette.TextMuted),
						s.Hover(s.Background(s.Palette.SurfaceHover)),
						s.Checked(s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent), s.FontWeight(s.Semibold)),
					).Children(func() {
					myui.Text(text)
				})
			}
		})

		myui.Show(func() bool { return d.err.Get() != "" }, func() {
			myui.Text(d.err).Style(s.NoShrink(true), s.Padding(4, 16), s.FontSize(13), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return d.liveDuplicate(a) != "" }, func() {
			myui.Text(func() string { return d.liveDuplicate(a) }).Style(s.NoShrink(true), s.Padding(4, 16), s.FontSize(13), s.TextColor(s.Palette.Danger))
		})

		myui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(4, 16, 28, 16), s.Gap(12)).Children(func() {
				myui.Dynamic(func() {
					tab := d.tab.Get()
					if tab == 0 {
						myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(16), s.Padding(4, 0)).Children(func() {
							kit.Switch(d.enabled, locales.SourceEditEnabled())
							kit.Switch(d.enabledExplore, locales.SourceEditEnabledExplore())
							kit.Switch(d.cookies, locales.SourceEditCookieJar())
						})
						myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							myui.Text(locales.SourceEditType()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
							myui.SelectNamed(d.typeSig, func() []string { n, _ := strconv.Atoi(d.typeSig.Get()); return typeOptionsFor(n) }, sourceTypeLabel).
								Label(locales.SourceEditType()).Style(s.Width(s.Fill))
						})
						myui.Show(func() bool {
							t, _ := strconv.Atoi(d.typeSig.Get())
							return t != 0
						}, func() {
							myui.Text(locales.SourceEditUnsupportedHint(sourceTypeLabel(d.typeSig.Peek()))).
								Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						})
					}
					for _, spec := range sourceEditTabFields(tab) {
						sig := d.str[spec.key]
						label := spec.label
						myui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
							if spec.area {
								myui.TextArea(sig).Lines(spec.min, spec.max).Label(label).Placeholder(label).
									Style(s.Width(s.Fill), s.MinWidth(0), s.Font("monospace"), s.FontSize(13))
							} else {
								myui.TextInput(sig).Label(label).Placeholder(label).Style(s.Width(s.Fill), s.MinWidth(0))
							}
						})
					}
				})
			})
		})
	})
}

func (a *App) sourceEditDialogs() {
	d := a.sourceEdit
	kit.AlertDialog(d.discardOpen, locales.SourceEditDiscardTitle(), locales.SourceEditDiscardDesc(), locales.SourceEditDiscardConfirm(), true, func() {
		a.closeSourceEdit()
	})
	keyboardDialog(d.pasteOpen, func(panel myui.Element) {
		panel.Label(locales.SourceEditPasteTitle()).Style(s.Width(500), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceEditPasteTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.SourceEditPasteHint()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.TextArea(d.pasteText).Lines(8, 16).Label(locales.SourceEditPasteLabel()).
			Style(s.Width(s.Fill), s.Font("monospace"))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { d.pasteOpen.Set(false) })
			kit.PlainPrimaryButton(locales.SourceEditPasteApply()).OnClick(func() {
				n, err := d.pasteJSON(d.pasteText.Peek())
				if err != nil {
					d.err.Set(err.Error())
					a.Toast(err.Error(), true)
					return
				}
				d.pasteOpen.Set(false)
				if n > 1 {
					a.Toast(locales.SourceEditPastedFirst(n), false)
				} else {
					a.Toast(locales.SourceEditPasted(), false)
				}
			})
		})
	})
}
