package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxImportBytes    = 16 << 20
	importTimeout     = 20 * time.Second
	importUserAgent   = "Legado"
	importNoUASuffix  = "#requestWithoutUA"
	importAcceptTypes = "application/json, text/plain;q=0.9, */*;q=0.8"
)

const (
	importKindBookSource  = "bookSource"
	importKindReplaceRule = "replaceRule"
	importKindDictRule    = "dictRule"
	importKindTextTocRule = "textTocRule"
)

func importKindLabel(kind string) string {
	switch kind {
	case importKindBookSource:
		return "书源"
	case importKindReplaceRule:
		return "替换规则"
	case importKindDictRule:
		return "字典规则"
	case importKindTextTocRule:
		return "TXT 目录规则"
	default:
		if kind == "" {
			return "未知内容"
		}
		return kind
	}
}

func stripImportNoUASuffix(s string) string {
	return strings.TrimSuffix(s, importNoUASuffix)
}

func isHTTPImportURL(s string) bool {
	if s == "" || strings.ContainsAny(s, "\r\n\t ") {
		return false
	}
	u, err := url.ParseRequestURI(s)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")
}

func isLegadoImportLink(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "legado://")
}

func legadoImportKind(path string) (string, bool) {
	switch strings.ToLower(strings.Trim(path, "/")) {
	case "booksource":
		return importKindBookSource, true
	case "replacerule":
		return importKindReplaceRule, true
	case "dictrule":
		return importKindDictRule, true
	case "texttocrule", "txttocrule":
		return importKindTextTocRule, true
	default:
		return "", false
	}
}

// unwrapLegadoImportLink extracts the import type and src URL from links like
// legado://import/bookSource?src=... and legado://booksource/importonline?src=...
func unwrapLegadoImportLink(raw string) (kind, src string, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", "", fmt.Errorf("导入链接格式无效：%w", err)
	}
	if !strings.EqualFold(u.Scheme, "legado") {
		return "", "", fmt.Errorf("导入链接格式无效")
	}
	host := strings.ToLower(u.Host)
	path := strings.Trim(u.Path, "/")
	switch host {
	case "import":
		k, ok := legadoImportKind(path)
		if !ok {
			return "", "", fmt.Errorf("不支持的导入链接类型：%s", path)
		}
		kind = k
	case "booksource", "rsssource", "replace", "dict", "dictrule", "texttocrule", "txttocrule":
		if !strings.EqualFold(path, "importonline") {
			return "", "", fmt.Errorf("无法识别的 legado 导入链接")
		}
		switch host {
		case "booksource":
			kind = importKindBookSource
		case "replace":
			kind = importKindReplaceRule
		case "dict", "dictrule":
			kind = importKindDictRule
		case "texttocrule", "txttocrule":
			kind = importKindTextTocRule
		default:
			return "", "", fmt.Errorf("不支持的导入链接类型：%s", host)
		}
	default:
		return "", "", fmt.Errorf("无法识别的 legado 导入链接")
	}
	src = strings.TrimSpace(u.Query().Get("src"))
	if src == "" {
		return "", "", fmt.Errorf("导入链接缺少 src 参数")
	}
	if u.Fragment == "requestWithoutUA" && !strings.HasSuffix(src, importNoUASuffix) {
		src += importNoUASuffix
	}
	return kind, src, nil
}

// fetchImportURL downloads an import document, honoring the #requestWithoutUA
// suffix by omitting the User-Agent header instead of sending "Legado".
func fetchImportURL(ctx context.Context, address string) (string, error) {
	raw := strings.TrimSpace(address)
	noUA := strings.HasSuffix(raw, importNoUASuffix)
	address = stripImportNoUASuffix(raw)
	if !isHTTPImportURL(address) {
		return "", fmt.Errorf("网址格式无效：%s", raw)
	}
	fetchCtx, cancel := context.WithTimeout(ctx, importTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, address, nil)
	if err != nil {
		return "", fmt.Errorf("网址格式无效：%w", err)
	}
	req.Header.Set("Accept", importAcceptTypes)
	if noUA {
		// An explicit empty value keeps net/http from adding its default User-Agent.
		req.Header.Set("User-Agent", "")
	} else {
		req.Header.Set("User-Agent", importUserAgent)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if errors.Is(fetchCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("下载超时（20 秒），请检查网络或稍后重试")
		}
		return "", fmt.Errorf("网络请求失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("服务器返回 HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxImportBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if errors.Is(fetchCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("下载超时（20 秒），请检查网络或稍后重试")
		}
		return "", fmt.Errorf("读取导入内容失败：%w", err)
	}
	if len(b) > maxImportBytes {
		return "", fmt.Errorf("导入内容超过 16 MB")
	}
	return string(b), nil
}

// resolveImportContent unwraps legado:// links and downloads plain http(s)
// addresses, returning the document text or the original JSON/pasted content.
func resolveImportContent(ctx context.Context, raw, wantKind string) (string, error) {
	text := strings.TrimSpace(raw)
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if text == "" {
		return "", fmt.Errorf("导入内容为空")
	}
	for depth := 0; depth < 4; depth++ {
		text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
		if isLegadoImportLink(text) {
			kind, src, err := unwrapLegadoImportLink(text)
			if err != nil {
				return "", err
			}
			if wantKind != "" && kind != wantKind {
				return "", fmt.Errorf("该链接用于导入%s，不能用于导入%s", importKindLabel(kind), importKindLabel(wantKind))
			}
			text = strings.TrimSpace(src)
			if text == "" {
				return "", fmt.Errorf("导入链接缺少 src 参数")
			}
			continue
		}
		if isHTTPImportURL(stripImportNoUASuffix(text)) {
			return fetchImportURL(ctx, text)
		}
		return text, nil
	}
	return "", fmt.Errorf("导入链接嵌套层级过深")
}
