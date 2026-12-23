package source

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"legado-mygo/core/archive"
	"legado-mygo/core/crypto"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

func init() {
	m := extensions.Methods
	m["unzipFile"] = unArchiveFileJS
	m["un7zFile"] = unArchiveFileJS
	m["unrarFile"] = unArchiveFileJS
	m["unArchiveFile"] = unArchiveFileJS
	m["getTxtInFolder"] = getTxtInFolderJS
	m["getZipByteArrayContent"] = zipByteArrayContentJS("zip")
	m["getRarByteArrayContent"] = zipByteArrayContentJS("rar")
	m["get7zByteArrayContent"] = zipByteArrayContentJS("7z")
	m["getZipStringContent"] = zipStringContentJS("zip")
	m["getRarStringContent"] = zipStringContentJS("rar")
	m["get7zStringContent"] = zipStringContentJS("7z")
}

func checkArchiveErr(c *script.Call, err error) {
	if err == nil {
		return
	}
	if errors.Is(err, archive.ErrUnsafePath) {
		c.Fail(script.Named("java.lang.SecurityException", err))
	}
	c.Check(err)
}

// unArchiveFileJS extracts into CacheDir/ArchiveTemp/<md5_16(name)> and
// returns that folder's relative path, as Android's unArchiveFile does.
func unArchiveFileJS(c *script.Call) any {
	t := env(c)
	zipPath := c.Str(0)
	if zipPath == "" {
		return ""
	}
	full := t.file(c, zipPath)
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		c.Failf("压缩文件不存在或不是文件：%s", zipPath)
	}
	format := archive.FormatOfName(filepath.Base(full))
	if format == "" {
		c.Failf("Unexpected file suffix: Only 7z rar zip Accepted")
	}
	backend, err := archive.ForFormat(format)
	if err != nil {
		c.Check(err)
	}

	root := filepath.Join(t.e.CacheDir, archive.TempFolderName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		c.Check(err)
	}
	cacheReal, err1 := filepath.EvalSymlinks(t.e.CacheDir)
	rootReal, err2 := filepath.EvalSymlinks(root)
	if err1 != nil || err2 != nil || (rootReal != cacheReal && !strings.HasPrefix(rootReal, cacheReal+string(filepath.Separator))) {
		c.Fail(script.Named("java.lang.SecurityException", errors.New("解压目录越界")))
	}
	sub := crypto.MD5Short(filepath.Base(full))
	dest := filepath.Join(root, sub)
	// Fresh folder so stale files from earlier extractions do not mix in.
	c.Check(os.RemoveAll(dest))

	f, err := os.Open(full)
	if err != nil {
		c.Check(err)
	}
	defer f.Close()
	_, err = backend.Extract(t.ctx, f, st.Size(), dest, nil, archive.DefaultLimits())
	checkArchiveErr(c, err)
	return archive.TempFolderName + "/" + sub
}

// maxFolderText is how much getTxtInFolder reads into memory at once.
const maxFolderText = 64 << 20

func getTxtInFolderJS(c *script.Call) any {
	t := env(c)
	p := c.Str(0)
	if p == "" {
		return ""
	}
	folder := t.file(c, p)
	if folder == filepath.Clean(t.e.CacheDir) {
		c.Fail(script.Named("java.lang.SecurityException", errors.New("不能读取并删除整个缓存目录")))
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	var parts []string
	room := int64(maxFolderText)
	for _, entry := range entries {
		if err := t.ctx.Err(); err != nil {
			c.Check(err)
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if info, err := entry.Info(); err != nil {
			continue
		} else if room -= info.Size(); room < 0 {
			c.Failf("文件夹内的文本超过 %d MB：%s", maxFolderText>>20, p)
		}
		b, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil {
			continue
		}
		s, err := decodeWithCharset(b, "", false)
		c.Check(err)
		parts = append(parts, s)
	}
	c.Check(os.RemoveAll(folder))
	return strings.Join(parts, "\n")
}

func archiveBytesFromURLArg(c *script.Call, arg string) []byte {
	t := env(c)
	if text.IsAbsURL(arg) {
		a, err := t.address(arg)
		c.Check(err)
		b, err := a.bytes()
		c.Check(err)
		return b
	}
	// Android HexUtil.decodeHex for non-URL input.
	b, err := text.HexDecode(arg)
	c.Check(err)
	return b
}

func zipByteArrayContentJS(format string) script.Method {
	return func(c *script.Call) any {
		backend, err := archive.ForFormat(format)
		if err != nil {
			c.Check(err)
		}
		data := archiveBytesFromURLArg(c, c.Str(0))
		entryPath := c.Str(1)
		b, err := backend.ReadEntry(env(c).ctx, bytes.NewReader(data), int64(len(data)), entryPath, archive.DefaultLimits())
		checkArchiveErr(c, err)
		if b == nil {
			return nil
		}
		return b
	}
}

func zipStringContentJS(format string) script.Method {
	readBytes := zipByteArrayContentJS(format)
	return func(c *script.Call) any {
		res := readBytes(c)
		if res == nil {
			return ""
		}
		b, ok := res.([]byte)
		if !ok {
			return ""
		}
		charset := ""
		if c.Len() >= 3 {
			charset = c.Str(2)
		}
		s, err := decodeWithCharset(b, charset, c.Len() >= 3)
		c.Check(err)
		return s
	}
}

// decodeWithCharset mirrors EncodingDetect + String(bytes, charset), honouring
// explicit charsets and BOMs before guessing.
func decodeWithCharset(b []byte, charsetName string, explicit bool) (string, error) {
	if explicit {
		cs, err := text.LookupCharset(charsetName)
		if err != nil {
			return "", err
		}
		return cs.Decode(text.TrimBOM(b)), nil
	}
	if len(b) >= 2 {
		if b[0] == 0xff && b[1] == 0xfe {
			cs, _ := text.LookupCharset("utf-16le")
			return cs.Decode(b[2:]), nil
		}
		if b[0] == 0xfe && b[1] == 0xff {
			cs, _ := text.LookupCharset("utf-16be")
			return cs.Decode(b[2:]), nil
		}
	}
	if len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf {
		return text.UTF8.Decode(b[3:]), nil
	}
	name := text.Detect(b)
	cs, err := text.LookupCharset(name)
	if err != nil {
		cs = text.UTF8
	}
	return cs.Decode(b), nil
}
