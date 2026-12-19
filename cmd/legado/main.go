// Command legado is a CLI debugger and runner for the legado-mygo rule engine.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `legado - Legado 规则引擎命令行调试工具

用法:
  legado [全局选项] <子命令> [参数]

全局选项:
  -db <路径>         SQLite 数据库路径（默认 :memory:）
  -cache <目录>      脚本缓存目录（默认禁用文件访问）
  -timeout <时长>    超时时间（默认 60s）
  -debug             输出规则调试日志
  -allow-bad-cert    允许不信任的 HTTPS 证书
  -json              以 JSON 格式输出结果

子命令:
  import <文件>                      导入书源 JSON 到数据库
  sources                            列出数据库中的书源
  export [书源URL]                   导出书源 JSON（保留未知字段）
  search -source <源> <关键词>       搜索书籍（支持 -page）
  explore -source <源>               列出发现分类或抓取指定分类（-kind/-url/-page）
  info -source <源> <书籍URL>        获取书籍详情
  toc -source <源> <书籍URL>         获取书籍目录
  content -source <源> <书籍URL>     获取正文（-chapter 序号，默认 0）
  debug -source <源> <关键词或URL>   按安卓调试流程跑完搜索→详情→目录→正文

注：-source 可填书源 JSON 文件路径（取第一个书源，可用 -index 指定序号）或数据库中的书源 URL。`)
}

type globalOpts struct {
	db           string
	cacheDir     string
	timeout      time.Duration
	debug        bool
	allowBadCert bool
	asJSON       bool
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("legado", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var g globalOpts
	fs.StringVar(&g.db, "db", ":memory:", "SQLite database path")
	fs.StringVar(&g.cacheDir, "cache", "", "script cache directory")
	fs.DurationVar(&g.timeout, "timeout", 60*time.Second, "operation timeout")
	fs.BoolVar(&g.debug, "debug", false, "print debug log")
	fs.BoolVar(&g.allowBadCert, "allow-bad-cert", false, "allow bad TLS certificates")
	fs.BoolVar(&g.asJSON, "json", false, "output as JSON")
	fs.Usage = func() { usage(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		usage(stderr)
		return errors.New("缺少子命令")
	}

	db, err := store.Open(g.db)
	if err != nil {
		return err
	}
	defer db.Close()

	eng := source.New(db)
	eng.CacheDir = g.cacheDir
	if g.debug {
		eng.Debug = func(m source.Message) {
			if m.State == source.StateSearchPage || m.State == source.StateInfoPage ||
				m.State == source.StateTocPage || m.State == source.StateContentPage {
				return
			}
			fmt.Fprintln(stderr, m.Text)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	cmd, sub := rest[0], rest[1:]
	switch cmd {
	case "import":
		return cmdImport(db, sub, stdout, stderr)
	case "sources":
		return cmdSources(db, g, stdout)
	case "export":
		return cmdExport(db, sub, stdout)
	case "search":
		return cmdSearch(ctx, eng, db, g, sub, stdout, stderr)
	case "explore":
		return cmdExplore(ctx, eng, db, g, sub, stdout, stderr)
	case "info":
		return cmdInfo(ctx, eng, db, g, sub, stdout, stderr)
	case "toc":
		return cmdToc(ctx, eng, db, g, sub, stdout, stderr)
	case "content":
		return cmdContent(ctx, eng, db, g, sub, stdout, stderr)
	case "debug":
		return cmdDebug(ctx, eng, db, g, sub, stdout, stderr)
	default:
		usage(stderr)
		return fmt.Errorf("未知子命令：%s", cmd)
	}
}

func loadSource(db *store.Store, spec string, idx int, allowBadCert bool) (*model.BookSource, error) {
	if spec == "" {
		return nil, errors.New("请用 -source 指定书源 JSON 文件或书源 URL")
	}
	var src *model.BookSource
	if st, err := os.Stat(spec); err == nil && !st.IsDir() {
		raw, err := os.ReadFile(spec)
		if err != nil {
			return nil, err
		}
		list, err := model.ParseSources(string(raw))
		if len(list) == 0 {
			if err != nil {
				return nil, err
			}
			return nil, errors.New("文件中没有有效书源")
		}
		if idx < 0 || idx >= len(list) {
			return nil, fmt.Errorf("书源序号 %d 越界（共 %d 个）", idx, len(list))
		}
		src = list[idx]
	} else {
		var err error
		src, err = db.Source(spec)
		if err != nil {
			return nil, err
		}
		if src == nil {
			return nil, fmt.Errorf("未找到书源：%s", spec)
		}
	}
	if allowBadCert {
		src.AllowBadCert = true
	}
	return src, nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdImport(db *store.Store, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("用法：legado -db <路径> import <书源.json>")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	list, parseErr := model.ParseSources(string(raw))
	if len(list) == 0 {
		if parseErr != nil {
			return parseErr
		}
		return errors.New("文件中没有书源")
	}
	if err := db.SaveSources(list...); err != nil {
		return err
	}
	unsupported := 0
	for _, s := range list {
		if why := s.Unsupported(); why != "" {
			unsupported++
			fmt.Fprintf(stderr, "已导入但标记不支持：%s (%s) — %s\n", s.Name, s.URL, why)
		}
	}
	if parseErr != nil {
		fmt.Fprintf(stderr, "部分项解析失败：%v\n", parseErr)
	}
	fmt.Fprintf(stdout, "已导入 %d 个书源（其中 %d 个不支持）\n", len(list), unsupported)
	return nil
}

func cmdSources(db *store.Store, g globalOpts, stdout io.Writer) error {
	list, err := db.Sources()
	if err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, list)
	}
	for i, s := range list {
		status := "启用"
		if !s.Enabled {
			status = "停用"
		}
		if why := s.Unsupported(); why != "" {
			status = "不支持:" + why
		}
		fmt.Fprintf(stdout, "[%d] %s (%s) [%s]\n", i, s.Name, s.URL, status)
	}
	return nil
}

func cmdExport(db *store.Store, args []string, stdout io.Writer) error {
	if len(args) > 0 {
		s, err := db.Source(args[0])
		if err != nil {
			return err
		}
		if s == nil {
			return fmt.Errorf("未找到书源：%s", args[0])
		}
		fmt.Fprintln(stdout, s.JSON())
		return nil
	}
	list, err := db.Sources()
	if err != nil {
		return err
	}
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = s.JSON()
	}
	fmt.Fprintf(stdout, "[%s]\n", strings.Join(parts, ",\n"))
	return nil
}

func cmdSearch(ctx context.Context, eng *source.Engine, db *store.Store, g globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var srcSpec string
	var idx, page int
	fs.StringVar(&srcSpec, "source", "", "source file or URL")
	fs.IntVar(&idx, "index", 0, "source index in file")
	fs.IntVar(&page, "page", 1, "page number")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("缺少搜索关键词")
	}
	src, err := loadSource(db, srcSpec, idx, g.allowBadCert)
	if err != nil {
		return err
	}
	books, err := eng.Search(ctx, src, strings.Join(fs.Args(), " "), page)
	if err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, books)
	}
	for i, b := range books {
		fmt.Fprintf(stdout, "[%d] %s — %s\n    URL: %s\n", i, b.Name, b.Author, b.URL)
		if b.LatestChapterTitle != "" {
			fmt.Fprintf(stdout, "    最新: %s\n", b.LatestChapterTitle)
		}
	}
	return nil
}

func cmdExplore(ctx context.Context, eng *source.Engine, db *store.Store, g globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("explore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var srcSpec, exploreURL string
	var idx, kind, page int
	fs.StringVar(&srcSpec, "source", "", "source file or URL")
	fs.IntVar(&idx, "index", 0, "source index in file")
	fs.IntVar(&kind, "kind", -1, "explore kind index")
	fs.StringVar(&exploreURL, "url", "", "explore URL")
	fs.IntVar(&page, "page", 1, "page number")
	if err := fs.Parse(args); err != nil {
		return err
	}
	src, err := loadSource(db, srcSpec, idx, g.allowBadCert)
	if err != nil {
		return err
	}
	if exploreURL == "" && kind < 0 {
		kinds, err := eng.ExploreKinds(ctx, src, false)
		if err != nil {
			return err
		}
		if g.asJSON {
			return writeJSON(stdout, kinds)
		}
		for i, k := range kinds {
			fmt.Fprintf(stdout, "[%d] %s :: %s\n", i, k.Title, k.URL)
		}
		return nil
	}
	if exploreURL == "" {
		kinds, err := eng.ExploreKinds(ctx, src, false)
		if err != nil {
			return err
		}
		if kind >= len(kinds) || kinds[kind].URL == "" {
			return fmt.Errorf("分类序号 %d 无效或无链接", kind)
		}
		exploreURL = kinds[kind].URL
	}
	books, err := eng.Explore(ctx, src, exploreURL, page)
	if err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, books)
	}
	for i, b := range books {
		fmt.Fprintf(stdout, "[%d] %s — %s (%s)\n", i, b.Name, b.Author, b.URL)
	}
	return nil
}

func cmdInfo(ctx context.Context, eng *source.Engine, db *store.Store, g globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("info", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var srcSpec string
	var idx int
	fs.StringVar(&srcSpec, "source", "", "source file or URL")
	fs.IntVar(&idx, "index", 0, "source index in file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("缺少书籍 URL")
	}
	src, err := loadSource(db, srcSpec, idx, g.allowBadCert)
	if err != nil {
		return err
	}
	b := &model.Book{URL: fs.Arg(0), Origin: src.URL, OriginName: src.Name, Type: src.BookType(), CanUpdate: true}
	if err := eng.Info(ctx, src, b, false); err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, b)
	}
	fmt.Fprintf(stdout, "书名: %s\n作者: %s\n分类: %s\n字数: %s\n最新: %s\n目录: %s\n简介:\n%s\n",
		b.Name, b.Author, b.Kind, b.WordCount, b.LatestChapterTitle, b.TocURL, b.Intro)
	return nil
}

func cmdToc(ctx context.Context, eng *source.Engine, db *store.Store, g globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("toc", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var srcSpec string
	var idx int
	fs.StringVar(&srcSpec, "source", "", "source file or URL")
	fs.IntVar(&idx, "index", 0, "source index in file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("缺少书籍 URL")
	}
	src, err := loadSource(db, srcSpec, idx, g.allowBadCert)
	if err != nil {
		return err
	}
	b := &model.Book{URL: fs.Arg(0), Origin: src.URL, OriginName: src.Name, Type: src.BookType(), CanUpdate: true}
	if err := eng.Info(ctx, src, b, false); err != nil {
		return err
	}
	chapters, err := eng.Toc(ctx, src, b, false)
	if err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, chapters)
	}
	for _, c := range chapters {
		mark := ""
		if c.IsVolume {
			mark = " [卷]"
		}
		if c.IsVip {
			mark += " [VIP]"
		}
		fmt.Fprintf(stdout, "[%d] %s%s (%s)\n", c.Index, c.Title, mark, c.URL)
	}
	return nil
}

func cmdContent(ctx context.Context, eng *source.Engine, db *store.Store, g globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("content", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var srcSpec string
	var idx, chIdx int
	fs.StringVar(&srcSpec, "source", "", "source file or URL")
	fs.IntVar(&idx, "index", 0, "source index in file")
	fs.IntVar(&chIdx, "chapter", 0, "chapter index")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("缺少书籍 URL")
	}
	src, err := loadSource(db, srcSpec, idx, g.allowBadCert)
	if err != nil {
		return err
	}
	b := &model.Book{URL: fs.Arg(0), Origin: src.URL, OriginName: src.Name, Type: src.BookType(), CanUpdate: true}
	if err := eng.Info(ctx, src, b, false); err != nil {
		return err
	}
	chapters, err := eng.Toc(ctx, src, b, false)
	if err != nil {
		return err
	}
	if chIdx < 0 || chIdx >= len(chapters) {
		return fmt.Errorf("章节序号 %d 越界（共 %d 章）", chIdx, len(chapters))
	}
	next := ""
	if chIdx+1 < len(chapters) {
		next = chapters[chIdx+1].URL
	}
	text, err := eng.Content(ctx, src, b, chapters[chIdx], next)
	if err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, map[string]any{"chapter": chapters[chIdx], "content": text})
	}
	fmt.Fprintf(stdout, "# %s\n\n%s\n", chapters[chIdx].Title, text)
	return nil
}

func cmdDebug(ctx context.Context, eng *source.Engine, db *store.Store, g globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("debug", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var srcSpec string
	var idx int
	fs.StringVar(&srcSpec, "source", "", "source file or URL")
	fs.IntVar(&idx, "index", 0, "source index in file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("缺少调试关键词或 URL")
	}
	src, err := loadSource(db, srcSpec, idx, g.allowBadCert)
	if err != nil {
		return err
	}
	if eng.Debug == nil {
		eng.Debug = func(m source.Message) {
			if m.State == source.StateSearchPage || m.State == source.StateInfoPage ||
				m.State == source.StateTocPage || m.State == source.StateContentPage {
				return
			}
			fmt.Fprintln(stderr, m.Text)
		}
	}
	res, err := eng.DebugSource(ctx, src, strings.Join(fs.Args(), " "))
	if err != nil {
		return err
	}
	if g.asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "书名: %s (%s)\n章节数: %d\n正文长度: %d 字\n",
		res.Book.Name, res.Book.Author, len(res.Chapters), len([]rune(res.Content)))
	return nil
}
