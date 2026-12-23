package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"legado-mygo/locales"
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
		return locales.ImportNetKindBookSource()
	case importKindReplaceRule:
		return locales.ImportNetKindReplaceRule()
	case importKindDictRule:
		return locales.ImportNetKindDictRule()
	case importKindTextTocRule:
		return locales.ImportNetKindTextTocRule()
	default:
		if kind == "" {
			return locales.ImportNetKindUnknown()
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
	t := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(t, "legado://") || strings.HasPrefix(t, "yuedu://")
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
		return "", "", fmt.Errorf("%s%w", locales.ImportNetInvalidLinkPrefix(), err)
	}
	if !strings.EqualFold(u.Scheme, "legado") && !strings.EqualFold(u.Scheme, "yuedu") {
		return "", "", errors.New(locales.ImportNetInvalidLink())
	}
	host := strings.ToLower(u.Host)
	path := strings.Trim(u.Path, "/")
	switch host {
	case "import":
		k, ok := legadoImportKind(path)
		if !ok {
			return "", "", errors.New(locales.ImportNetUnsupportedKind(path))
		}
		kind = k
	case "booksource", "rsssource", "replace", "dict", "dictrule", "texttocrule", "txttocrule":
		if !strings.EqualFold(path, "importonline") {
			return "", "", errors.New(locales.ImportNetUnknownLink())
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
			return "", "", errors.New(locales.ImportNetUnsupportedKind(host))
		}
	default:
		return "", "", errors.New(locales.ImportNetUnknownLink())
	}
	src = strings.TrimSpace(u.Query().Get("src"))
	if src == "" {
		return "", "", errors.New(locales.ImportNetMissingSrc())
	}
	if u.Fragment == "requestWithoutUA" && !strings.HasSuffix(src, importNoUASuffix) {
		src += importNoUASuffix
	}
	return kind, src, nil
}

// fetchImportURL downloads an import document, honoring the #requestWithoutUA
// suffix by omitting the User-Agent header instead of sending "Legado".
func fetchImportURL(ctx context.Context, address string) (string, error) {
	body, _, err := fetchImportURLMeta(ctx, address)
	return body, err
}

// fetchImportURLMeta also returns the response's bare lowercase Content-Type.
func fetchImportURLMeta(ctx context.Context, address string) (string, string, error) {
	raw := strings.TrimSpace(address)
	noUA := strings.HasSuffix(raw, importNoUASuffix)
	address = stripImportNoUASuffix(raw)
	if !isHTTPImportURL(address) {
		return "", "", fmt.Errorf("%s", locales.ImportNetInvalidURL(raw))
	}
	fetchCtx, cancel := context.WithTimeout(ctx, importTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, address, nil)
	if err != nil {
		return "", "", fmt.Errorf("%s%w", locales.ImportNetInvalidURLPrefix(), err)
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
			return "", "", ctxErr
		}
		if errors.Is(fetchCtx.Err(), context.DeadlineExceeded) {
			return "", "", fmt.Errorf("%s", locales.ImportNetTimeout())
		}
		return "", "", fmt.Errorf("%s%w", locales.ImportNetRequestFailedPrefix(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("%s", locales.ImportNetHTTPStatus(resp.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxImportBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", "", ctxErr
		}
		if errors.Is(fetchCtx.Err(), context.DeadlineExceeded) {
			return "", "", fmt.Errorf("%s", locales.ImportNetTimeout())
		}
		return "", "", fmt.Errorf("%s%w", locales.ImportNetReadFailedPrefix(), err)
	}
	if len(b) > maxImportBytes {
		return "", "", fmt.Errorf("%s", locales.ImportNetTooLarge())
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return string(b), strings.ToLower(ct), nil
}

// resolveImportContent unwraps legado:// links and downloads plain http(s)
// addresses, returning the document text or the original JSON/pasted content.
func resolveImportContent(ctx context.Context, raw, wantKind string) (string, error) {
	text := strings.TrimSpace(raw)
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if text == "" {
		return "", fmt.Errorf("%s", locales.ImportNetEmpty())
	}
	for depth := 0; depth < 4; depth++ {
		text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
		if isLegadoImportLink(text) {
			kind, src, err := unwrapLegadoImportLink(text)
			if err != nil {
				return "", err
			}
			if wantKind != "" && kind != wantKind {
				return "", fmt.Errorf("%s", locales.ImportNetKindMismatch(importKindLabel(kind), importKindLabel(wantKind)))
			}
			text = strings.TrimSpace(src)
			if text == "" {
				return "", fmt.Errorf("%s", locales.ImportNetMissingSrc())
			}
			continue
		}
		if isHTTPImportURL(stripImportNoUASuffix(text)) {
			return fetchImportURL(ctx, text)
		}
		return text, nil
	}
	return "", fmt.Errorf("%s", locales.ImportNetLinkTooDeep())
}
