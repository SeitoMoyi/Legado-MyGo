package kit

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

func TestIconsParseAndRegistry(t *testing.T) {
	names := IconNames()
	if !slices.IsSorted(names) {
		t.Fatalf("IconNames not sorted: %v", names)
	}
	if len(names) != len(iconRegistry) {
		t.Fatalf("IconNames count %d != registry %d", len(names), len(iconRegistry))
	}
	if len(names) < 53 {
		t.Fatalf("icon count = %d, want at least 53", len(names))
	}
	required := []string{
		"book-open", "compass", "search", "globe", "library", "layers", "settings",
		"plus", "refresh-cw", "download", "upload", "ellipsis", "ellipsis-vertical",
		"chevron-right", "chevron-left", "chevron-down", "arrow-left", "x", "check",
		"trash-2", "pencil", "copy", "share-2", "qr-code", "folder-open", "filter",
		"arrow-up-down", "layout-grid", "list", "sliders-horizontal", "sun", "moon",
		"monitor", "bookmark", "type", "palette", "sparkles", "wand-2", "clock", "cloud",
		"hard-drive", "info", "shield", "log-in", "bug", "eye", "repeat", "refresh-ccw",
		"file-text", "book-marked", "arrow-up", "arrow-down",
	}
	for _, name := range required {
		if Named(name) == nil {
			t.Errorf("missing icon %q", name)
		}
	}
	for _, name := range names {
		icon := Named(name)
		if icon == nil {
			t.Errorf("Named(%q) is nil", name)
		}
	}
	if Named("not-a-real-icon") != nil {
		t.Fatal("unknown icon name should return nil")
	}

	getters := []*myui.SVG{
		BookOpen(), Compass(), Search(), Globe(), Library(), Layers(), Settings(),
		Plus(), RefreshCw(), Download(), Upload(), MoreHorizontal(), MoreVertical(),
		ChevronRight(), ChevronLeft(), ChevronDown(), ArrowLeft(), X(), Check(),
		Trash2(), Edit(), Pencil(), Copy(), Share2(), QrCode(), FolderOpen(), Filter(),
		ArrowUpDown(), LayoutGrid(), List(), SlidersHorizontal(), Sun(), Moon(),
		Monitor(), Bookmark(), Type(), Palette(), Sparkles(), Wand2(), Clock(),
		Cloud(), HardDrive(), Info(), Shield(), LogIn(), Bug(), Eye(), Repeat(),
		RefreshCcw(), FileText(), BookMarked(), ArrowUp(), ArrowDown(),
	}
	for i, icon := range getters {
		if icon == nil {
			t.Errorf("exported icon getter %d returned nil", i)
		}
	}

	tt := myui.NewTester(func() {
		myui.Column().Style(s.Padding(8)).Children(func() {
			for _, name := range names {
				icon := Named(name)
				myui.Icon(icon).Style(s.Width(20), s.Height(20))
			}
		})
	}, 240, 400)
	defer tt.Close()
	tt.Frame()
}

func TestTokensAndHelpers(t *testing.T) {
	if LightTokens.Dark || !DarkTokens.Dark {
		t.Fatalf("token Dark flags = light %v dark %v", LightTokens.Dark, DarkTokens.Dark)
	}
	if got := ThemeTokens(false); got != LightTokens {
		t.Fatal("ThemeTokens(false) != LightTokens")
	}
	if got := ThemeTokens(true); got != DarkTokens {
		t.Fatal("ThemeTokens(true) != DarkTokens")
	}
	light := LightTokens
	dark := DarkTokens

	checkColor := func(name string, got, want s.Color) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
	checkColor("light background", light.Background, s.RGB(255, 255, 255))
	checkColor("light card", light.Card, s.RGB(255, 255, 255))
	checkColor("light popover", light.Popover, s.RGB(255, 255, 255))
	checkColor("light sidebar", light.Sidebar, s.Hex("#fafafa"))
	checkColor("light foreground", light.Foreground, s.Hex("#262626"))
	checkColor("light border", light.Border, s.RGBA(0, 0, 0, 0.08))
	checkColor("dark border", dark.Border, s.RGBA(255, 255, 255, 0.10))
	if light.Background == dark.Background || light.Card == dark.Card || light.Foreground == dark.Foreground {
		t.Fatal("light and dark tokens should differ")
	}
	if light.Primary == dark.Primary || dark.Sidebar == light.Sidebar {
		t.Fatal("theme-specific tokens should differ")
	}

	for _, tok := range []Tokens{light, dark} {
		if tok.RadiusXS != 4 || tok.RadiusSM != 6 || tok.RadiusMD != 8 ||
			tok.RadiusLG != 10 || tok.RadiusXL != 12 || tok.Radius2XL != 16 {
			t.Errorf("radii = %+v", tok)
		}
		if tok.Success.A == 0 || tok.Warning.A == 0 || tok.Info.A == 0 || tok.Destructive.A == 0 {
			t.Errorf("status tokens missing color: %+v", tok)
		}
	}

	if got := Alpha(s.RGBA(10, 20, 30, 0.8), 0.5); got.A < 101 || got.A > 103 {
		t.Errorf("Alpha(0.8, 0.5) alpha = %d, want about 102", got.A)
	}
	if got := Alpha(s.RGBA(10, 20, 30, 1), -1); got.A != 0 {
		t.Errorf("Alpha negative clamp = %d, want 0", got.A)
	}
	if got := Alpha(s.RGBA(10, 20, 30, 0.2), 4); got.A != 51 {
		t.Errorf("Alpha high clamp = %d, want 51", got.A)
	}
	mid := Mix(s.RGB(0, 0, 0), s.RGB(255, 255, 255), 0.5)
	if mid.R < 127 || mid.R > 128 || mid.G != mid.R || mid.B != mid.R || mid.A != 255 {
		t.Errorf("Mix midpoint = %+v", mid)
	}
	if got := Mix(s.RGB(1, 2, 3), s.RGB(200, 201, 202), 0); got != s.RGB(1, 2, 3) {
		t.Errorf("Mix t=0 = %+v", got)
	}
	if got := Mix(s.RGB(1, 2, 3), s.RGB(200, 201, 202), 1); got != s.RGB(200, 201, 202) {
		t.Errorf("Mix t=1 = %+v", got)
	}

	for _, isDark := range []bool{false, true} {
		tok := ThemeTokens(isDark)
		th := AppTheme(isDark)
		if th.Dark != isDark || th.Background != tok.Background || th.Surface != tok.Card {
			t.Errorf("AppTheme(%v) mismatch: %+v", isDark, th)
		}
		if th.Text != tok.Foreground || th.TextMuted != tok.MutedForeground {
			t.Errorf("AppTheme(%v) text colors mismatch", isDark)
		}
		if th.Accent != tok.Primary || th.AccentText != tok.PrimaryForeground || th.Danger != tok.Destructive {
			t.Errorf("AppTheme(%v) accent/danger mismatch", isDark)
		}
		if CurrentTheme(isDark).Dark != isDark {
			t.Errorf("CurrentTheme(%v) mismatch", isDark)
		}
		_ = PanelShadow(tok)
		_ = CardStyle(tok)
		_ = SurfaceStyle(tok)
	}

	if got := CurrentTokens(); got != LightTokens {
		t.Errorf("CurrentTokens outside a UI = %+v, want LightTokens", got)
	}
	var current Tokens
	tt := myui.NewTester(func() {
		current = CurrentTokens()
		myui.Column().Children(func() {
			myui.Column().Style(CardStyle(LightTokens)).Children(func() {
				myui.Text("卡片样式")
			})
			myui.Column().Style(SurfaceStyle(LightTokens), s.Height(20))
			myui.Column().Style(PanelShadow(LightTokens), s.Height(20))
		})
	}, 300, 200)
	defer tt.Close()
	tt.Frame()
	if current != LightTokens {
		t.Errorf("CurrentTokens inside light UI = %+v, want LightTokens", current)
	}
	if !tt.HasText("卡片样式") {
		t.Fatalf("CardStyle did not render content: %q", tt.Texts())
	}
}

func TestAdaptiveButtonNarrowAndWide(t *testing.T) {
	clicks := 0
	view := func() {
		myui.Column().Style(s.Padding(16)).Children(func() {
			AdaptiveButton(Search(), "搜索", "搜索书源", Primary, func() { clicks++ })
		})
	}
	tt := myui.NewTester(view, 360, 700)
	defer tt.Close()
	tt.Frame()

	if tt.HasExactText("搜索") {
		t.Fatalf("narrow AdaptiveButton should hide visible text: %q", tt.Texts())
	}
	r, ok := tt.Find("搜索书源")
	if !ok {
		t.Fatalf("narrow AdaptiveButton missing accessible label: %q", tt.Texts())
	}
	if r.W < 38 || r.H < 40 || r.W-r.H > 1 || r.H-r.W > 1 {
		t.Errorf("narrow AdaptiveButton rect = %+v, want square at least 38x40", r)
	}
	if err := tt.Click("搜索书源"); err != nil {
		t.Fatal(err)
	}
	if clicks != 1 {
		t.Fatalf("narrow click count = %d", clicks)
	}

	tt.Resize(800, 700)
	tt.Frame()
	if !tt.HasExactText("搜索") {
		t.Fatalf("wide AdaptiveButton should show text: %q", tt.Texts())
	}
	r, ok = tt.Find("搜索书源")
	if !ok {
		t.Fatalf("wide AdaptiveButton missing accessible label: %q", tt.Texts())
	}
	if r.H < 40 || r.W <= r.H {
		t.Errorf("wide AdaptiveButton rect = %+v, want icon+label wider than tall", r)
	}
	if err := tt.Click("搜索书源"); err != nil {
		t.Fatal(err)
	}
	if clicks != 2 {
		t.Fatalf("wide click count = %d", clicks)
	}

	tt.Resize(360, 700)
	tt.Frame()
	if tt.HasExactText("搜索") {
		t.Fatalf("resized narrow AdaptiveButton still shows text: %q", tt.Texts())
	}
}

func TestAlertDialogConfirmAndCancel(t *testing.T) {
	open := myui.NewSignal(false)
	confirmed, canceled := 0, 0
	view := func() {
		myui.Column().Children(func() {
			myui.Button("删除项目").OnClick(func() { open.Set(true) })
			AlertDialog(open, "确认删除", "删除后无法恢复", "删除", true, func() { confirmed++ })
		})
	}
	tt := myui.NewTester(view, 400, 700)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("删除项目"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !open.Peek() || !tt.HasText("确认删除") || !tt.HasText("删除后无法恢复") {
		t.Fatalf("dialog did not open: open=%v texts=%q", open.Peek(), tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	canceled++
	if open.Peek() || tt.HasText("删除后无法恢复") {
		t.Fatalf("cancel did not close dialog: open=%v texts=%q", open.Peek(), tt.Texts())
	}

	if err := tt.Click("删除项目"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if confirmed != 1 {
		t.Fatalf("confirm callback count = %d, want 1", confirmed)
	}
	if open.Peek() {
		t.Fatalf("confirm did not close dialog")
	}
	if canceled != 1 {
		t.Fatalf("cancel count changed: %d", canceled)
	}
}

func TestCompactSheetOpensAnchorsAndCloses(t *testing.T) {
	open := myui.NewSignal(false)
	view := func() {
		myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			myui.Button("打开面板").OnClick(func() { open.Set(true) })
			CompactSheet(open, 0.5, func() {
				myui.Column().Label("紧凑面板").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					myui.Text("面板内容")
					myui.Button("关闭面板").OnClick(func() { open.Set(false) })
				})
			})
		})
	}
	tt := myui.NewTester(view, 360, 800)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("打开面板"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !open.Peek() || !tt.HasText("面板内容") {
		t.Fatalf("sheet did not open: open=%v texts=%q", open.Peek(), tt.Texts())
	}
	r, ok := tt.Find("紧凑面板")
	if !ok {
		t.Fatalf("sheet content not found: %q", tt.Texts())
	}
	if r.X < -0.5 || r.X+r.W > 360.5 {
		t.Errorf("sheet content does not fit 360px: %+v", r)
	}
	if r.Y+r.H > 800.5 || r.Y < 350 {
		t.Errorf("sheet content not bottom-anchored: %+v", r)
	}
	if r.H > 400.5 {
		t.Errorf("sheet content height %v exceeds half of 800", r.H)
	}
	if err := tt.Click("关闭面板"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if open.Peek() || tt.HasText("面板内容") {
		t.Fatalf("sheet did not close: open=%v texts=%q", open.Peek(), tt.Texts())
	}

	// Opening again works after closing.
	if err := tt.Click("打开面板"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("面板内容") {
		t.Fatalf("sheet did not reopen: %q", tt.Texts())
	}
}

func TestComponentsRenderAndInteract(t *testing.T) {
	listClicks := 0
	segmentChoice := -1
	actionClicks := 0
	view := func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
			PageHeader("设置", "副标题", func() {
				Button("返回", Outline, SM, func() { actionClicks++ }).Label("返回上一页")
			}, func() {
				IconButton(Sun(), "切换日间", Outline, func() { actionClicks++ })
			})
			Card(false, func() {
				myui.Column().Style(s.Padding(8), s.Gap(6)).Children(func() {
					Badge("已完成", Success)
					ListRowLabeled(BookOpen(), "示例条目", "说明文字", "3", "打开示例条目", func() { listClicks++ })
				})
			})
			Segmented([]string{"书架", "发现", "搜索"}, 0, func(i int) { segmentChoice = i })
			EmptyState(Search(), "没有结果", "换个关键词试试", func() {
				Button("重试", Primary, MD, func() { actionClicks++ })
			})
		})
	}
	tt := myui.NewTester(view, 360, 700)
	defer tt.Close()
	tt.Frame()

	for _, text := range []string{"设置", "副标题", "已完成", "示例条目", "说明文字", "没有结果", "换个关键词试试", "书架", "发现", "搜索"} {
		if !tt.HasText(text) {
			t.Errorf("missing %q in %q", text, tt.Texts())
		}
	}
	if r, ok := tt.Find("设置"); !ok || r.X < -0.5 || r.X+r.W > 360.5 {
		t.Errorf("PageHeader title out of bounds at 360px: ok=%v rect=%+v", ok, r)
	}
	if err := tt.Click("打开示例条目"); err != nil {
		t.Fatal(err)
	}
	if listClicks != 1 {
		t.Fatalf("ListRow click count = %d", listClicks)
	}
	if err := tt.Click("返回上一页"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("切换日间"); err != nil {
		t.Fatal(err)
	}
	if actionClicks != 2 {
		t.Fatalf("header action click count = %d", actionClicks)
	}
	if err := tt.Click("发现"); err != nil {
		t.Fatal(err)
	}
	if segmentChoice != 1 {
		t.Fatalf("Segmented choice = %d, want 1", segmentChoice)
	}
	if err := tt.Click("重试"); err != nil {
		t.Fatal(err)
	}
	if actionClicks != 3 {
		t.Fatalf("empty action click count = %d", actionClicks)
	}
}

// A finger opens a menu with nothing highlighted; the keyboard highlights the
// first item.
func TestMenuHighlightsOnlyForKeyboard(t *testing.T) {
	highlighted, chosen := false, false
	tt := myui.NewTester(func() {
		IconMenuButton(MoreHorizontal(), "菜单", Ghost, func(m *myui.Menu) {
			m.Item("第一项").OnHighlight(func(on bool) { highlighted = on }).OnClick(func() { chosen = true })
			m.Item("第二项")
		})
	}, 400, 400)
	defer tt.Close()
	tt.Frame()
	tap := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q on screen: %q", label, tt.Texts())
		}
		tt.FingerDown(r.Center())
		tt.FingerUp(r.Center())
		tt.Frame()
		tt.Frame()
	}
	tap("菜单")
	if !tt.HasText("第一项") {
		t.Fatal("a tap did not open the menu")
	}
	if highlighted {
		t.Fatal("a tap highlighted the first item")
	}
	tap("第一项")
	if !chosen || tt.HasText("第一项") {
		t.Fatalf("tapping an item: chosen=%v, menu still open=%v", chosen, tt.HasText("第一项"))
	}
	if err := tt.Focus("菜单"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if !highlighted {
		t.Fatal("Enter did not highlight the first item")
	}
}
