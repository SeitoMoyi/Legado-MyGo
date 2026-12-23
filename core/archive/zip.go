package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type zipBackend struct{}

func (zipBackend) Format() string { return "zip" }

// CleanEntryName normalizes an archive entry name and rejects absolute or
// parent-traversing paths. dir reports a directory entry. clean == "" with a
// nil error means an entry to skip (such as "." or "./").
func CleanEntryName(name string) (clean string, dir bool, err error) {
	if strings.ContainsRune(name, 0) {
		return "", false, fmt.Errorf("%w：文件名包含空字符", ErrUnsafePath)
	}
	s := strings.ReplaceAll(name, "\\", "/")
	// Reject drive prefixes such as C:/x before cleaning removes nothing of them.
	if len(s) >= 2 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' {
		return "", false, fmt.Errorf("%w：%s", ErrUnsafePath, name)
	}
	trimmed := strings.TrimRight(s, "/")
	if trimmed == "" {
		return "", true, nil
	}
	c := path.Clean(s)
	if strings.HasPrefix(c, "/") || c == ".." || strings.HasPrefix(c, "../") {
		return "", false, fmt.Errorf("%w：%s", ErrUnsafePath, name)
	}
	if c == "." {
		return "", true, nil
	}
	isDir := strings.HasSuffix(s, "/")
	return c, isDir, nil
}

// EntryName returns the filename of a ZIP entry, decoding legacy GBK names
// when they are neither flagged UTF-8 nor valid UTF-8 bytes.
func EntryName(f *zip.File) string { return decodeEntryName(f.Name) }

func decodeEntryName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	b, err := simplifiedchinese.GBK.NewDecoder().Bytes([]byte(name))
	if err != nil || !utf8.Valid(b) {
		return strings.ToValidUTF8(string(b), "\ufffd")
	}
	return string(b)
}

func openZip(r io.ReaderAt, size int64) (*zip.Reader, error) {
	if size <= 0 {
		return nil, errors.New("ZIP 压缩包为空")
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("无法打开 ZIP 压缩包：%w", err)
	}
	return zr, nil
}

func isZipLink(f *zip.File) bool {
	return f.Mode()&fs.ModeSymlink != 0
}

func checkLimits(uncomp, comp uint64, maxEntry, maxTotal int64, maxRatio uint64, ratioMin int64, runningTotal int64) (int64, error) {
	if maxEntry > 0 && uncomp > uint64(maxEntry) {
		return runningTotal, fmt.Errorf("%w：单个文件解压后超过 %d 字节", ErrArchiveBomb, maxEntry)
	}
	if maxRatio > 0 && uncomp >= uint64(ratioMin) {
		if comp == 0 || uncomp/comp > maxRatio {
			return runningTotal, fmt.Errorf("%w：压缩比超过 %d", ErrArchiveBomb, maxRatio)
		}
	}
	if maxTotal > 0 {
		if uncomp > uint64(maxTotal) || runningTotal > maxTotal-int64(uncomp) {
			return runningTotal, fmt.Errorf("%w：解压总大小超过 %d 字节", ErrArchiveBomb, maxTotal)
		}
		return runningTotal + int64(uncomp), nil
	}
	return runningTotal, nil
}

func normalizeLimits(l Limits) Limits {
	d := DefaultLimits()
	if l.MaxEntries <= 0 {
		l.MaxEntries = d.MaxEntries
	}
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = d.MaxTotalBytes
	}
	if l.MaxEntryBytes <= 0 {
		l.MaxEntryBytes = d.MaxEntryBytes
	}
	if l.MaxRatio == 0 {
		l.MaxRatio = d.MaxRatio
	}
	if l.RatioMinBytes <= 0 {
		l.RatioMinBytes = d.RatioMinBytes
	}
	return l
}

func (zipBackend) List(r io.ReaderAt, size int64, limits Limits) ([]Entry, error) {
	limits = normalizeLimits(limits)
	zr, err := openZip(r, size)
	if err != nil {
		return nil, err
	}
	if len(zr.File) > limits.MaxEntries {
		return nil, fmt.Errorf("%w：文件数量超过 %d", ErrArchiveBomb, limits.MaxEntries)
	}
	out := make([]Entry, 0, len(zr.File))
	seen := map[string]bool{}
	for _, f := range zr.File {
		clean, isDir, err := CleanEntryName(EntryName(f))
		if err != nil {
			return nil, err
		}
		if isDir || clean == "" || isZipLink(f) {
			continue
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, Entry{Name: clean, UncompressedSize: f.UncompressedSize64, CompressedSize: f.CompressedSize64})
	}
	return out, nil
}

func (zipBackend) Extract(ctx context.Context, r io.ReaderAt, size int64, destDir string, filter func(string) bool, limits Limits) ([]string, error) {
	limits = normalizeLimits(limits)
	zr, err := openZip(r, size)
	if err != nil {
		return nil, err
	}
	if len(zr.File) > limits.MaxEntries {
		return nil, fmt.Errorf("%w：文件数量超过 %d", ErrArchiveBomb, limits.MaxEntries)
	}
	root, err := prepareDestRoot(destDir)
	if err != nil {
		return nil, err
	}
	var (
		written []string
		total   int64
	)
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clean, isDir, err := CleanEntryName(EntryName(f))
		if err != nil {
			return nil, err
		}
		if clean == "" {
			continue
		}
		target := filepath.Join(root, filepath.FromSlash(clean))
		if !withinRoot(root, target) {
			return nil, fmt.Errorf("%w：%s", ErrUnsafePath, clean)
		}
		if isDir {
			if err := makeSafeDir(root, target); err != nil {
				return nil, err
			}
			continue
		}
		if isZipLink(f) {
			continue
		}
		if filter != nil && !filter(clean) {
			continue
		}
		if f.Flags&0x1 != 0 {
			return nil, fmt.Errorf("不支持加密的 ZIP 文件项：%s", clean)
		}
		if _, err := checkLimits(f.UncompressedSize64, f.CompressedSize64, limits.MaxEntryBytes, 0, limits.MaxRatio, limits.RatioMinBytes, total); err != nil {
			return nil, fmt.Errorf("%s：%w", clean, err)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("解压 %s 失败：%w", clean, err)
		}
		n, err := writeEntry(ctx, root, rc, target, limits.MaxEntryBytes)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("解压 %s 失败：%w", clean, err)
		}
		total += n
		if limits.MaxTotalBytes > 0 && total > limits.MaxTotalBytes {
			_ = os.Remove(target)
			return nil, fmt.Errorf("%w：解压总大小超过 %d 字节", ErrArchiveBomb, limits.MaxTotalBytes)
		}
		written = append(written, target)
	}
	return written, nil
}

// writeEntry streams one file into target, enforcing byte limits against what
// was actually read rather than trusting the header sizes.
func writeEntry(ctx context.Context, root string, r io.Reader, target string, maxEntry int64) (int64, error) {
	if err := makeSafeDir(root, filepath.Dir(target)); err != nil {
		return 0, err
	}
	if st, err := os.Lstat(target); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(target); err != nil {
				return 0, err
			}
		} else if st.IsDir() {
			return 0, fmt.Errorf("目标是文件夹：%s", target)
		}
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	cleanup := func() {
		_ = out.Close()
		_ = os.Remove(target)
	}
	lr := io.Reader(&ctxReader{ctx: ctx, r: r})
	if maxEntry > 0 {
		lr = io.LimitReader(lr, maxEntry+1)
	}
	n, err := io.Copy(out, lr)
	if err != nil {
		cleanup()
		return 0, err
	}
	if maxEntry > 0 && n > maxEntry {
		cleanup()
		return 0, fmt.Errorf("%w：单个文件解压后超过 %d 字节", ErrArchiveBomb, maxEntry)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(target)
		return 0, err
	}
	return n, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (zipBackend) ReadEntry(ctx context.Context, r io.ReaderAt, size int64, name string, limits Limits) ([]byte, error) {
	limits = normalizeLimits(limits)
	zr, err := openZip(r, size)
	if err != nil {
		return nil, err
	}
	if len(zr.File) > limits.MaxEntries {
		return nil, fmt.Errorf("%w：文件数量超过 %d", ErrArchiveBomb, limits.MaxEntries)
	}
	want, _, err := CleanEntryName(name)
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clean, isDir, err := CleanEntryName(EntryName(f))
		if err != nil {
			return nil, err
		}
		if isDir || clean == "" || isZipLink(f) {
			continue
		}
		if clean != name && clean != want {
			continue
		}
		if f.Flags&0x1 != 0 {
			return nil, fmt.Errorf("不支持加密的 ZIP 文件项：%s", clean)
		}
		maxBytes := int64(64 << 20)
		if limits.MaxEntryBytes > 0 && limits.MaxEntryBytes < maxBytes {
			maxBytes = limits.MaxEntryBytes
		}
		_, err = checkLimits(f.UncompressedSize64, f.CompressedSize64, maxBytes, maxBytes, limits.MaxRatio, limits.RatioMinBytes, 0)
		if err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		lr := io.Reader(&ctxReader{ctx: ctx, r: rc})
		lr = io.LimitReader(lr, maxBytes+1)
		buf, err := io.ReadAll(lr)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(buf)) > maxBytes {
			return nil, fmt.Errorf("%w：文件超过 %d 字节", ErrArchiveBomb, maxBytes)
		}
		return buf, nil
	}
	return nil, nil
}

func prepareDestRoot(destDir string) (string, error) {
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(destDir)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(real)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("解压目标不是文件夹：%s", destDir)
	}
	return real, nil
}

func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// makeSafeDir creates dir and its parents inside root, refusing any symlink
// along the way so an earlier archive entry cannot redirect later writes.
func makeSafeDir(root, dir string) error {
	if !withinRoot(root, dir) {
		return fmt.Errorf("%w：%s", ErrUnsafePath, dir)
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if err := os.Mkdir(cur, 0o700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return fmt.Errorf("%w：%s", ErrUnsafePath, cur)
		}
	}
	return nil
}
