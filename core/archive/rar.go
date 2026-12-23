package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"

	"github.com/nwaples/rardecode/v2"
)

// maxRarDictionary bounds the memory for one archive. WinRAR's own default is
// 32 MB; an archive may ask for gigabytes, which a phone does not have.
const maxRarDictionary = 128 << 20

type rarBackend struct{}

func init() { RegisterBackend(rarBackend{}) }

func (rarBackend) Format() string { return "rar" }

// errRarStop ends a walk early without an error.
var errRarStop = errors.New("stop")

// walkRar calls fn for each file in archive order; content is readable until fn
// returns. Files can depend on the ones before them (a "solid" archive), so
// going past a file may decode it, and what that costs is checked here too.
func walkRar(ctx context.Context, r io.ReaderAt, size int64, limits Limits, fn func(name string, h *rardecode.FileHeader, content io.Reader) error) (err error) {
	// The decoder gets untrusted files: a mistake in it must not end the app.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("RAR 压缩包已损坏：%v", p)
		}
	}()
	if size <= 0 {
		return errors.New("RAR 压缩包为空")
	}
	src := &ctxReader{ctx: ctx, r: io.NewSectionReader(r, 0, size)}
	rr, err := rardecode.NewReader(src, rardecode.MaxDictionarySize(maxRarDictionary))
	if err != nil {
		return rarError(err)
	}
	var solid int64
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := rr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return rarError(err)
		}
		if n > limits.MaxEntries {
			return fmt.Errorf("%w：文件数量超过 %d", ErrArchiveBomb, limits.MaxEntries)
		}
		if h.Solid {
			// In a solid archive the packed size of one file says little, so
			// the ratio is that of everything decoded so far to the archive.
			solid, err = checkLimits(uint64(max(h.UnPackedSize, 0)), uint64(size), 0, limits.MaxTotalBytes, 0, 0, solid)
			if err == nil && solid >= limits.RatioMinBytes && uint64(solid)/uint64(size) > limits.MaxRatio {
				err = fmt.Errorf("%w：压缩比超过 %d", ErrArchiveBomb, limits.MaxRatio)
			}
			if err != nil {
				return err
			}
		}
		clean, isDir, err := CleanEntryName(decodeEntryName(h.Name))
		if err != nil {
			return err
		}
		if clean == "" || isDir || h.IsDir || h.LinkType != 0 || h.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		if err := fn(clean, h, rarContent{rr}); err != nil {
			if err == errRarStop {
				return nil
			}
			return err
		}
	}
}

// rarContent gives the decoder's errors in the app's own words.
type rarContent struct{ r io.Reader }

func (c rarContent) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if err != nil && err != io.EOF {
		err = rarError(err)
	}
	return n, err
}

func rarError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted), errors.Is(err, rardecode.ErrBadPassword):
		return errors.New("不支持加密的 RAR 压缩包")
	case errors.Is(err, rardecode.ErrMultiVolume):
		return errors.New("不支持分卷的 RAR 压缩包")
	case errors.Is(err, rardecode.ErrDictionaryTooLarge):
		return fmt.Errorf("RAR 压缩包需要的内存超过 %d MB", maxRarDictionary>>20)
	}
	return fmt.Errorf("无法读取 RAR 压缩包：%w", err)
}

// checkRarFile applies the limits to one file that will be read.
func checkRarFile(h *rardecode.FileHeader, maxEntry int64, limits Limits) error {
	if h.Encrypted {
		return errors.New("不支持加密的 RAR 压缩包")
	}
	if h.UnKnownSize {
		return nil // reading stops at maxEntry
	}
	ratio := limits.MaxRatio
	if h.Solid {
		ratio = 0 // walkRar has checked it
	}
	_, err := checkLimits(uint64(max(h.UnPackedSize, 0)), uint64(max(h.PackedSize, 0)), maxEntry, 0, ratio, limits.RatioMinBytes, 0)
	return err
}

func (rarBackend) List(r io.ReaderAt, size int64, limits Limits) ([]Entry, error) {
	var out []Entry
	seen := map[string]bool{}
	err := walkRar(context.Background(), r, size, normalizeLimits(limits), func(name string, h *rardecode.FileHeader, _ io.Reader) error {
		if !seen[name] {
			seen[name] = true
			out = append(out, Entry{Name: name, UncompressedSize: uint64(max(h.UnPackedSize, 0)), CompressedSize: uint64(max(h.PackedSize, 0))})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (rarBackend) Extract(ctx context.Context, r io.ReaderAt, size int64, destDir string, filter func(string) bool, limits Limits) ([]string, error) {
	limits = normalizeLimits(limits)
	root, err := prepareDestRoot(destDir)
	if err != nil {
		return nil, err
	}
	var (
		written []string
		total   int64
	)
	err = walkRar(ctx, r, size, limits, func(name string, h *rardecode.FileHeader, content io.Reader) error {
		if filter != nil && !filter(name) {
			return nil
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		if !withinRoot(root, target) {
			return fmt.Errorf("%w：%s", ErrUnsafePath, name)
		}
		if err := checkRarFile(h, limits.MaxEntryBytes, limits); err != nil {
			return fmt.Errorf("%s：%w", name, err)
		}
		left := limits.MaxTotalBytes - total
		if left <= 0 { // writeEntry takes 0 as "no limit"
			return fmt.Errorf("%w：解压总大小超过 %d 字节", ErrArchiveBomb, limits.MaxTotalBytes)
		}
		n, err := writeEntry(ctx, root, content, target, min(limits.MaxEntryBytes, left))
		if err != nil {
			return fmt.Errorf("解压 %s 失败：%w", name, err)
		}
		total += n
		written = append(written, target)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return written, nil
}

func (rarBackend) ReadEntry(ctx context.Context, r io.ReaderAt, size int64, name string, limits Limits) ([]byte, error) {
	limits = normalizeLimits(limits)
	want, _, err := CleanEntryName(name)
	if err != nil {
		return nil, err
	}
	maxBytes := min(int64(64<<20), limits.MaxEntryBytes)
	var out []byte
	err = walkRar(ctx, r, size, limits, func(got string, h *rardecode.FileHeader, content io.Reader) error {
		if got != want {
			return nil
		}
		if err := checkRarFile(h, maxBytes, limits); err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(content, maxBytes+1))
		if err != nil {
			return err
		}
		if int64(len(b)) > maxBytes {
			return fmt.Errorf("%w：文件超过 %d 字节", ErrArchiveBomb, maxBytes)
		}
		out = b
		if out == nil {
			out = []byte{}
		}
		return errRarStop
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
