// Package testserver runs local HTTP and HTTPS servers with deterministic
// fixtures so all engine tests run completely offline.
package testserver

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// LocalOnlyDialer refuses any connection outside loopback so tests can never
// hit external hosts.
func LocalOnlyDialer(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("测试禁止访问外部地址：%s", addr)
		}
	}
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

// Server holds a local httptest.Server and counters for test assertions.
type Server struct {
	*httptest.Server
	Hits      atomic.Int64
	mu        sync.Mutex
	counts    map[string]int
	lastPut   string
	annotHits int
}

// Start starts a plain HTTP mock server.
func Start() *Server {
	s := &Server{counts: map[string]int{}}
	s.Server = httptest.NewServer(s.routes())
	return s
}

// StartTLS starts an HTTPS mock server with a self-signed certificate.
func StartTLS() *Server {
	s := &Server{counts: map[string]int{}}
	s.Server = httptest.NewTLSServer(s.routes())
	return s
}

// Count returns how many times path was requested.
func (s *Server) Count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[path]
}

// LastPut returns the body of the last PUT to /api/user/read-history/.
func (s *Server) LastPut() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastPut
}

// AnnotateHits returns how many times /api/annotate was called.
func (s *Server) AnnotateHits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.annotHits
}

func (s *Server) hit(path string) int {
	s.Hits.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[path]++
	return s.counts[path]
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// Echo request details as JSON.
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/echo")
		body, _ := io.ReadAll(r.Body)
		hdrs := map[string]string{}
		for k, v := range r.Header {
			hdrs[k] = strings.Join(v, ", ")
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method": r.Method,
			"path":   r.URL.Path,
			"query":  r.URL.RawQuery,
			"body":   string(body),
			"header": hdrs,
			"cookie": r.Header.Get("Cookie"),
		})
	})

	// Cookies endpoints.
	mux.HandleFunc("/cookies/set", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/cookies/set")
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "sess123", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "pref", Value: "dark", Path: "/", MaxAge: 3600})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("cookies-set"))
	})
	mux.HandleFunc("/cookies/check", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/cookies/check")
		_, _ = w.Write([]byte(r.Header.Get("Cookie")))
	})

	// Flaky endpoint for retry testing: fails twice with 503 then succeeds.
	mux.HandleFunc("/flaky", func(w http.ResponseWriter, r *http.Request) {
		n := s.hit("/flaky")
		if n <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("busy"))
			return
		}
		_, _ = w.Write([]byte("ok-after-retry"))
	})

	// Gzipped HTML page.
	mux.HandleFunc("/gzip/page", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/gzip/page")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte("<html><body><h1>压缩页面</h1></body></html>"))
		_ = gz.Close()
	})

	// XML without declaration.
	mux.HandleFunc("/xml/book", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/xml/book")
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write([]byte("<book><name>XML书名</name><author>XML作者</author></book>"))
	})

	// Redirect endpoint.
	mux.HandleFunc("/redirect/to-book", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/redirect/to-book")
		http.Redirect(w, r, "/book/1", http.StatusFound)
	})

	// Script library and cache file endpoints.
	mux.HandleFunc("/lib/helper.js", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/lib/helper.js")
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write([]byte(`function wrapTitle(s) { return "【" + s + "】"; }`))
	})
	mux.HandleFunc("/files/note.txt", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/files/note.txt")
		_, _ = w.Write([]byte("缓存文件内容-v1"))
	})

	// Standard HTML novel site: search, info, multi-page TOC, multi-page content.
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/search")
		q := r.URL.Query().Get("q")
		if q == "直达详情" {
			http.Redirect(w, r, "/book/1", http.StatusFound)
			return
		}
		if q == "精确书名" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><body><div class="results">
				<div class="item"><h3 class="title"><a href="/book/2">精确书名</a></h3><span class="author">其他作者</span></div>
				<div class="item"><h3 class="title"><a href="/book/1">精确书名</a></h3><span class="author">测试君</span></div>
			</div></body></html>`))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><body>
		<div class="results">
			<div class="item">
				<h3 class="title"><a href="/book/1">%s：第一部 作者：测试君</a></h3>
				<span class="author">作者：测试君</span>
				<span class="kind">玄幻</span><span class="kind">连载</span>
				<span class="words">125000</span>
				<span class="last">第4章 终幕</span>
				<p class="intro">第一段简介<br>第二段简介</p>
				<img class="cover" src="/img/1.jpg">
			</div>
			<div class="item">
				<h3 class="title"><a href="/book/2">%s：外传</a></h3>
				<span class="author">另一位 著</span>
				<span class="kind">科幻</span>
				<span class="words">8500</span>
				<span class="last">第1章 启程</span>
				<p class="intro">外传简介</p>
				<img class="cover" src="/img/2.jpg">
			</div>
		</div></body></html>`, q, q)
	})

	// GBK-encoded search page.
	mux.HandleFunc("/gbk/search", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/gbk/search")
		rawQ := r.URL.Query().Get("q")
		if decoded, err := simplifiedchinese.GBK.NewDecoder().String(rawQ); err == nil && decoded != "" {
			rawQ = decoded
		}
		html := fmt.Sprintf(`<html><head><meta charset="gbk"></head><body>
		<div class="book"><a href="/book/1">%s传</a><span class="author">古风作者</span></div>
		</body></html>`, rawQ)
		gbkBytes, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(html))
		w.Header().Set("Content-Type", "text/html; charset=gbk")
		_, _ = w.Write(gbkBytes)
	})

	mux.HandleFunc("/book/1", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/book/1")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
		<h1 id="name">测试小说：第一部</h1>
		<div id="author">作者：测试君</div>
		<div class="tags"><span>玄幻</span><span>热销</span></div>
		<div id="words">125000</div>
		<div id="latest">第4章 终幕</div>
		<div id="intro"><p>简介第一段&amp;重点</p><p>简介第二段</p></div>
		<img id="cover" src="/img/1-hd.jpg">
		<a id="toc-link" href="/book/1/toc?page=1">查看目录</a>
		</body></html>`))
	})

	// Sequential multi-page TOC: page 1 -> page 2 -> end.
	mux.HandleFunc("/book/1/toc", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/book/1/toc")
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if page == "" || page == "1" {
			_, _ = w.Write([]byte(`<html><body>
			<ul id="chapters">
				<li class="vol"><span>第一卷 初章</span></li>
				<li><a href="/book/1/ch/1">第一章 起程</a><em class="time">2026-01-01</em></li>
				<li><a href="/book/1/ch/2">第二章 相遇</a><em class="time">2026-01-02</em></li>
			</ul>
			<a class="next-toc" href="/book/1/toc?page=2">下一页</a>
			</body></html>`))
			return
		}
		_, _ = w.Write([]byte(`<html><body>
		<ul id="chapters">
			<li><a href="/book/1/ch/3" data-vip="true">第三章 试炼</a><em class="time">2026-01-03</em></li>
			<li><a href="/book/1/ch/4">第四章 终幕</a><em class="time">2026-01-04</em></li>
		</ul>
		</body></html>`))
	})

	// Concurrent multi-page TOC: page 1 lists pages 2 and 3 simultaneously.
	mux.HandleFunc("/book/1/toc-concurrent", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/book/1/toc-concurrent")
		p := r.URL.Query().Get("p")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch p {
		case "2":
			_, _ = w.Write([]byte(`<html><body><ul id="chapters"><li><a href="/book/1/ch/2">第二章</a></li></ul></body></html>`))
		case "3":
			_, _ = w.Write([]byte(`<html><body><ul id="chapters"><li><a href="/book/1/ch/3">第三章</a></li></ul></body></html>`))
		default:
			_, _ = w.Write([]byte(`<html><body>
			<ul id="chapters"><li><a href="/book/1/ch/1">第一章</a></li></ul>
			<div class="pages">
				<a href="/book/1/toc-concurrent?p=2">2</a>
				<a href="/book/1/toc-concurrent?p=3">3</a>
			</div>
			</body></html>`))
		}
	})

	// Multi-page chapter content: /book/1/ch/1 -> /book/1/ch/1?p=2 -> links to /book/1/ch/2 (must stop!)
	mux.HandleFunc("/book/1/ch/1", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/book/1/ch/1")
		p := r.URL.Query().Get("p")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if p == "2" {
			_, _ = w.Write([]byte(`<html><body>
			<div id="content"><p>第一章第二页正文。</p><p>广告文本请删除</p></div>
			<a class="next-page" href="/book/1/ch/2">下一章</a>
			</body></html>`))
			return
		}
		_, _ = w.Write([]byte(`<html><body>
		<h2 class="ch-title">第一章 起程（修订）</h2>
		<div id="content"><p>第一章第一页&nbsp;正文。</p><img src="/img/ch1.png"></div>
		<a class="next-page" href="/book/1/ch/1?p=2">下一页</a>
		</body></html>`))
	})

	// Concurrent multi-page content.
	mux.HandleFunc("/book/1/ch/2", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/book/1/ch/2")
		p := r.URL.Query().Get("p")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch p {
		case "2":
			_, _ = w.Write([]byte(`<html><body><div id="content"><p>第二章分片二。</p></div></body></html>`))
		case "3":
			_, _ = w.Write([]byte(`<html><body><div id="content"><p>第二章分片三。</p></div></body></html>`))
		default:
			_, _ = w.Write([]byte(`<html><body>
			<div id="content"><p>第二章分片一。</p></div>
			<div class="next-multi">
				<a href="/book/1/ch/2?p=2">p2</a>
				<a href="/book/1/ch/2?p=3">p3</a>
			</div>
			</body></html>`))
		}
	})

	// ---- Mock ESJ Zone site (matching testdata/sources/esjzone.json) ----
	mux.HandleFunc("/tags-01/", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/tags-01/")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
		<div class="row">
			<div class="col-lg-3">
				<div class="lazyload" data-src="/covers/esj1.jpg">img</div>
				<h5 class="card-title"><a href="/detail/166001.html">勇者异世界日志</a></h5>
				<div class="card-author"><a href="/author/1">白银作者</a></div>
				<div class="card-ep"><a href="/forum/166001/2.html">第2话 旅途</a></div>
				<div class="card-other"><div class="column">浏览</div><div class="column">32500字</div></div>
				<div class="card-other"><div>a</div><div>b</div><div>128收藏</div></div>
				<div class="card-other"><div>a</div><div>b</div><div>45留言</div></div>
			</div>
		</div></body></html>`))
	})
	mux.HandleFunc("/detail/166001.html", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/detail/166001.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
		<h2>勇者异世界日志</h2>
		<div class="product-gallery"><img src="/covers/esj1-full.jpg"></div>
		<ul class="list-unstyled">
			<li>類型: 日輕</li>
			<li>作者: <a href="/author/1">白银作者</a></li>
			<li>更新日期: 2026-12-01</li>
			<li>状态: 连载中</li>
		</ul>
		<div class="hidden-xs"><div class="display-3">4.8</div></div>
		<span id="txt">共 32500 字</span>
		<section class="m-t-20"><a class="tag">异世界</a><a class="tag">冒险</a></section>
		<div class="description"><p>勇者踏上旅途的故事。</p></div>
		<div id="chapterList">
			<p class="non">第一卷 序幕</p>
			<a href="/forum/166001/1.html" data-title="第1话 起点">第1话 起点</a>
			<details><summary>第二卷 远行</summary></details>
			<a href="/forum/166001/2.html" data-title="第2话 旅途">第2话 旅途</a>
		</div>
		</body></html>`))
	})
	mux.HandleFunc("/forum/166001/", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/forum/166001/")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
		<div class="forum-content"><p>清晨的阳光洒在王都石板路上。</p><p>勇者背起行囊出发了。</p></div>
		</body></html>`))
	})

	// ---- Mock Novelia (机翻机器人) API (matching testdata/sources/novelia.json) ----
	mux.HandleFunc("/api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/v1/auth/login")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("mock-jwt-token"))
	})
	mux.HandleFunc("/api/user/favored", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/user/favored")
		if r.Header.Get("Authorization") != "Bearer mock-jwt-token" {
			_, _ = w.Write([]byte("Token不合法或者过期"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"favoredWeb":[{"id":"fav1","title":"默认收藏"}]}`))
	})
	mux.HandleFunc("/api/user/read-history/", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/user/read-history/")
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.lastPut = r.Method + " " + r.URL.Path + " " + string(b)
		s.mu.Unlock()
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/api/annotate", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/annotate")
		s.mu.Lock()
		s.annotHits++
		s.mu.Unlock()
		var req struct {
			Paragraphs []string `json:"paragraphs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		out := make([]string, len(req.Paragraphs))
		for i, p := range req.Paragraphs {
			out[i] = p + "(注)"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"paragraphs": out})
	})
	mux.HandleFunc("/api/novel", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/novel")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{
			"items": [
				{
					"providerId": "syosetu",
					"novelId": "n1234ab",
					"titleZh": "异世界轻小说",
					"titleJp": "異世界ライトノベル",
					"type": "连载中",
					"attentions": ["R15"],
					"keywords": ["魔法", "冒险"],
					"updateAt": 1700000000,
					"total": 10,
					"baidu": 2,
					"youdao": 3,
					"gpt": 4,
					"sakura": 10
				}
			]
		}`))
	})
	mux.HandleFunc("/api/novel/syosetu/n1234ab/chapter/", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/novel/syosetu/n1234ab/chapter/")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{
			"sakuraParagraphs": ["第一段樱花译文。", "<图片>https://i.pximg.net/img/1.jpg", "第二段樱花译文。"],
			"gptParagraphs": ["第一段GPT译文。"],
			"paragraphs": ["第一段原文。", "第二段原文。"]
		}`))
	})
	mux.HandleFunc("/api/novel/syosetu/n1234ab", func(w http.ResponseWriter, r *http.Request) {
		s.hit("/api/novel/syosetu/n1234ab")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{
			"titleZh": "异世界轻小说",
			"titleJp": "異世界ライトノベル",
			"authors": [{"name": "山田太郎"}],
			"introductionZh": "这是中文简介。",
			"introductionJp": "これは日本語の紹介です。",
			"type": "连载中",
			"attentions": ["R15"],
			"keywords": ["魔法"],
			"totalCharacters": 54321,
			"syncAt": 1700000000,
			"toc": [
				{"titleZh": "第一卷 起始", "titleJp": "第一巻 始まり"},
				{"chapterId": "c1", "titleZh": "第1章 异世界召唤", "titleJp": "第1章 異世界召喚", "createAt": 1700000100},
				{"chapterId": "c2", "titleZh": "第2章 魔法测试", "titleJp": "第2章 魔法テスト", "createAt": 1700000200}
			]
		}`))
	})

	// Delay / rate-limit probe endpoint.
	mux.HandleFunc("/rate", func(w http.ResponseWriter, r *http.Request) {
		n := s.hit("/rate")
		_, _ = w.Write([]byte(strconv.Itoa(n)))
	})

	return mux
}
