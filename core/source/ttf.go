package source

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
	"legado-mygo/core/ttf"
)

// Android CacheManager keeps an LruCache<QueryTTF>(4).
const ttfCacheSize = 4

var fontLRU = struct {
	sync.Mutex
	list *list.List
	keys map[string]*list.Element
}{list: list.New(), keys: map[string]*list.Element{}}

type fontCacheEntry struct {
	key  string
	font *ttf.Font
}

func fontCacheGet(key string) *ttf.Font {
	fontLRU.Lock()
	defer fontLRU.Unlock()
	if el, ok := fontLRU.keys[key]; ok {
		fontLRU.list.MoveToFront(el)
		return el.Value.(*fontCacheEntry).font
	}
	return nil
}

func fontCachePut(key string, font *ttf.Font) {
	fontLRU.Lock()
	defer fontLRU.Unlock()
	if el, ok := fontLRU.keys[key]; ok {
		el.Value.(*fontCacheEntry).font = font
		fontLRU.list.MoveToFront(el)
		return
	}
	el := fontLRU.list.PushFront(&fontCacheEntry{key: key, font: font})
	fontLRU.keys[key] = el
	for fontLRU.list.Len() > ttfCacheSize {
		back := fontLRU.list.Back()
		ent := back.Value.(*fontCacheEntry)
		delete(fontLRU.keys, ent.key)
		fontLRU.list.Remove(back)
	}
}

type queryTTFOwner struct {
	font *ttf.Font
	once sync.Once
	u2g  *jre.Object
	u2id *jre.Object
	g2u  *jre.Object
}

func (*queryTTFOwner) JavaClass() *script.Class { return queryTTFClass }

var queryTTFClass = &script.Class{
	Name: "io.legado.app.model.analyzeRule.QueryTTF",
	Methods: map[string]script.Method{
		"getGlyfIdByUnicode": func(c *script.Call) any {
			return c.This.(*queryTTFOwner).font.GetGlyfID(int(c.Int(0)))
		},
		"getGlyfByUnicode": func(c *script.Call) any {
			s := c.This.(*queryTTFOwner).font.GetGlyfByUnicode(int(c.Int(0)))
			if s == nil {
				return nil
			}
			return *s
		},
		"getGlyfById": func(c *script.Call) any {
			s := c.This.(*queryTTFOwner).font.GetGlyfByID(int(c.Int(0)))
			if s == nil {
				return nil
			}
			return *s
		},
		"getUnicodeByGlyf": func(c *script.Call) any {
			if c.Null(0) {
				return 0
			}
			return c.This.(*queryTTFOwner).font.GetUnicodeByGlyf(c.Str(0))
		},
		"isBlankUnicode": func(c *script.Call) any {
			return ttf.IsBlankUnicode(int(c.Int(0)))
		},
	},
}

func (o *queryTTFOwner) buildMaps() {
	o.u2g, o.u2id, o.g2u = jre.NewObject(), jre.NewObject(), jre.NewObject()
	for k, v := range o.font.UnicodeToGlyph() {
		key := strconv.Itoa(k)
		if v == nil {
			o.u2g.Set(key, nil)
		} else {
			o.u2g.Set(key, *v)
		}
	}
	for k, v := range o.font.UnicodeToGlyphID() {
		o.u2id.Set(strconv.Itoa(k), v)
	}
	// glyphToUnicode shares entries with GetUnicodeByGlyf lookups; fill from map.
	for k, v := range o.font.GlyphToUnicodeMap() {
		o.g2u.Set(k, v)
	}
}

func (o *queryTTFOwner) JavaGet(rt *script.Runtime, key string) goja.Value {
	if key != "unicodeToGlyph" && key != "unicodeToGlyphId" && key != "glyphToUnicode" {
		return nil
	}
	o.once.Do(o.buildMaps)
	switch key {
	case "unicodeToGlyph":
		return rt.ToJS(o.u2g)
	case "unicodeToGlyphId":
		return rt.ToJS(o.u2id)
	default:
		return rt.ToJS(o.g2u)
	}
}

func init() {
	extensions.Methods["queryTTF"] = queryTTFJS
	extensions.Methods["queryBase64TTF"] = func(c *script.Call) any {
		env(c).log("queryBase64TTF(String)方法已过时,并将在未来删除；请无脑使用queryTTF(Any)替代，新方法支持传入 url、本地文件、base64、ByteArray 自动判断&自动缓存，特殊情况需禁用缓存请传入第二可选参数false:Boolean")
		return queryTTFFrom(c, 0, true)
	}
	extensions.Methods["replaceFont"] = replaceFontJS
}

func queryTTFJS(c *script.Call) any {
	return queryTTFFrom(c, 0, c.Bool(1, true))
}

func queryTTFFrom(c *script.Call, argIdx int, useCache bool) any {
	if c.Null(argIdx) {
		return nil
	}
	t := env(c)
	switch v := c.Any(argIdx).(type) {
	case string:
		if v == "" {
			return nil
		}
		key := sha256Hex([]byte(v))
		if useCache {
			if cached := fontCacheGet(key); cached != nil {
				return &queryTTFOwner{font: cached}
			}
		}
		data := fontBytesFromString(c, t, v)
		if data == nil {
			return nil
		}
		font, err := ttf.Parse(data)
		if err != nil {
			c.Fail(fmt.Errorf("[queryTTF] 获取字体处理类出错: %w", err))
		}
		if useCache {
			fontCachePut(key, font)
		}
		return &queryTTFOwner{font: font}
	case []byte:
		if useCache {
			key := sha256Hex(v)
			if cached := fontCacheGet(key); cached != nil {
				return &queryTTFOwner{font: cached}
			}
			font, err := ttf.Parse(v)
			if err != nil {
				c.Fail(fmt.Errorf("[queryTTF] 获取字体处理类出错: %w", err))
			}
			fontCachePut(key, font)
			return &queryTTFOwner{font: font}
		}
		font, err := ttf.Parse(v)
		if err != nil {
			c.Fail(fmt.Errorf("[queryTTF] 获取字体处理类出错: %w", err))
		}
		return &queryTTFOwner{font: font}
	case goja.ArrayBuffer:
		b := append([]byte(nil), v.Bytes()...)
		return queryTTFFromBytes(c, b, useCache)
	default:
		return nil
	}
}

func queryTTFFromBytes(c *script.Call, b []byte, useCache bool) any {
	key := sha256Hex(b)
	if useCache {
		if cached := fontCacheGet(key); cached != nil {
			return &queryTTFOwner{font: cached}
		}
	}
	font, err := ttf.Parse(b)
	if err != nil {
		c.Fail(fmt.Errorf("[queryTTF] 获取字体处理类出错: %w", err))
	}
	if useCache {
		fontCachePut(key, font)
	}
	return &queryTTFOwner{font: font}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fontBytesFromString resolves URL, local CacheDir regular file, or base64.
func fontBytesFromString(c *script.Call, t *task, s string) []byte {
	if text.IsAbsURL(s) {
		a, err := t.address(s)
		c.Check(err)
		b, err := a.bytes()
		c.Check(err)
		return b
	}
	if t.e.CacheDir != "" {
		if local, ok := localFontPath(t.e.CacheDir, s); ok {
			if st, err := os.Stat(local); err == nil && st.Mode().IsRegular() {
				if st.Size() > 64<<20 {
					c.Failf("字体文件太大：%s", s)
				}
				b, err := os.ReadFile(local)
				c.Check(err)
				return b
			}
		}
	}
	if strings.TrimSpace(s) == "" {
		return nil
	}
	b, err := text.Base64Decode(s)
	c.Check(err)
	return b
}

// localFontPath returns a safe CacheDir path without throwing on non-path
// strings (such as base64 strings containing '/').
func localFontPath(cacheDir, s string) (string, bool) {
	if strings.ContainsRune(s, 0) || strings.Contains(s, "\n") || strings.Contains(s, "\r") {
		return "", false
	}
	norm := strings.ReplaceAll(s, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		// Leading '/' in Android getFile is relative to cache root.
		norm = strings.TrimPrefix(norm, "/")
	}
	clean := path.Clean("/" + norm)
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return "", false
		}
	}
	full := filepath.Join(cacheDir, filepath.FromSlash(clean))
	root, err := filepath.EvalSymlinks(cacheDir)
	if err != nil {
		return "", false
	}
	if st, err := os.Lstat(full); err != nil {
		return full, true
	} else if st.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	// Verify resolved existing path stays inside cache root.
	if real, err := filepath.EvalSymlinks(full); err == nil {
		if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
			return "", false
		}
	}
	return full, true
}

func replaceFontJS(c *script.Call) any {
	textIn := c.Str(0)
	errQ, ok1 := asQueryTTF(c, 1)
	corrQ, ok2 := asQueryTTF(c, 2)
	if !ok1 || !ok2 || errQ == nil || corrQ == nil || errQ.font == nil || corrQ.font == nil {
		return textIn
	}
	filter := c.Bool(3, false)
	var out strings.Builder
	for _, r := range textIn {
		cp := int(r)
		if ttf.IsBlankUnicode(cp) {
			out.WriteRune(r)
			continue
		}
		glyf := errQ.font.GetGlyfByUnicode(cp)
		if errQ.font.GetGlyfID(cp) == 0 {
			glyf = nil
		}
		if filter && glyf == nil {
			continue
		}
		g := ""
		if glyf != nil {
			g = *glyf
		}
		if code := corrQ.font.GetUnicodeByGlyf(g); code != 0 {
			out.WriteRune(rune(code))
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func asQueryTTF(c *script.Call, idx int) (*queryTTFOwner, bool) {
	if c.Null(idx) {
		return nil, false
	}
	q, ok := c.Any(idx).(*queryTTFOwner)
	return q, ok
}
