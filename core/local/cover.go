package local

import (
	"fmt"
	"io"
)

const defaultCoverMaxBytes = 8 << 20

// Cover reads the cover image embedded in a local EPUB. TXT books and EPUBs
// without a cover return nil, nil; the UI draws its default cover for them.
func Cover(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = defaultCoverMaxBytes
	}
	format, err := DetectFormat(path)
	if err != nil {
		return nil, err
	}
	if format == FormatMOBI {
		b, err := openMOBICached(path)
		if err != nil {
			return nil, wrapMOBIError("cover", err)
		}
		data, err := b.Cover(maxBytes)
		if err != nil {
			return nil, wrapMOBIError("cover", err)
		}
		return data, nil
	}
	if format != FormatEPUB {
		return nil, nil
	}
	a, err := openEPUB(path)
	if err != nil {
		return nil, err
	}
	defer a.close()
	if a.cover == "" {
		return nil, nil
	}
	f := a.files[a.cover]
	if f == nil {
		return nil, nil
	}
	if f.UncompressedSize64 > uint64(maxBytes) {
		return nil, fmt.Errorf("EPUB 封面超过 %d MB", maxBytes>>20)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("读取 EPUB 封面失败：%w", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 EPUB 封面失败：%w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("EPUB 封面超过 %d MB", maxBytes>>20)
	}
	return data, nil
}
