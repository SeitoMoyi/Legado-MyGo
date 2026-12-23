package fonts

import (
	"errors"
	"log"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

const (
	registeredFamily = "LegadoSerif"
	defaultChain     = "Noto Serif CJK SC, Noto Sans CJK SC"
	registeredChain  = "LegadoSerif, Noto Serif CJK SC, Noto Sans CJK SC"
)

var (
	initOnce   sync.Once
	registered atomic.Bool
)

// ReaderFont returns the font fallback chain for body text in the reader.
func ReaderFont() string {
	if registered.Load() {
		return registeredChain
	}
	return defaultChain
}

// NeedsDashSplit reports whether characters the serif font fuses, such as "——"
// and "――", should be split into distinct spans before shaping to avoid the
// Android MyGo shaping overlap bug.
func NeedsDashSplit() bool {
	return runtime.GOOS == "android"
}

// InitAsync registers the simplified Chinese serif face in the background
// (primarily needed on Android where the system TTC defaults to Japanese glyph variants).
// When registration completes, onReady (if non-nil) is invoked.
func InitAsync(onReady func()) {
	initOnce.Do(func() {
		paths := candidateTTCPaths()
		if len(paths) == 0 {
			return
		}
		go func() {
			for _, p := range paths {
				if !registerCollectionFace(p, "Noto Serif CJK SC", registeredFamily) {
					continue
				}
				registered.Store(true)
				if onReady != nil {
					onReady()
				}
				return
			}
		}()
	})
}

// registerCollectionFace registers the font named face of the collection at
// path as family.
func registerCollectionFace(path, face, family string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	found, ok := findFace(f, face)
	if !ok {
		return false
	}
	if byPath(path, found.index, family) {
		return true
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	data := extractFace(f, found, info.Size())
	return data != nil && ui.RegisterFont(data, family) == nil
}

// RegisterFile registers the font file at path, whose content is data, as
// family.
func RegisterFile(path string, data []byte, family string) error {
	if byPath(path, 0, family) {
		return nil
	}
	return ui.RegisterFont(data, family)
}

// byPath registers a font by its file where the system can, which needs far
// less memory than ui.RegisterFont. It reports false for the caller to use that.
func byPath(path string, index int, family string) bool {
	err := registerPath(path, index, family)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		log.Printf("按文件注册字体失败，改为读入内存：%v", err)
	}
	return err == nil
}

func candidateTTCPaths() []string {
	if runtime.GOOS == "android" {
		return []string{"/system/fonts/NotoSerifCJK-Regular.ttc"}
	}
	return []string{
		"/usr/share/fonts/noto-cjk/NotoSerifCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSerifCJK-Regular.ttc",
	}
}
