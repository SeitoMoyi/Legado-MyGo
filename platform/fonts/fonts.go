package fonts

import (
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

// InitAsync extracts and registers the simplified Chinese serif face in the background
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
				data, err := os.ReadFile(p)
				if err != nil {
					continue
				}
				face := ExtractFace(data, "Noto Serif CJK SC")
				if len(face) == 0 {
					continue
				}
				if err := ui.RegisterFont(face, registeredFamily); err == nil {
					registered.Store(true)
					if onReady != nil {
						onReady()
					}
					return
				}
			}
		}()
	})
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
