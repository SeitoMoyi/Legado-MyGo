package mobi_test

import (
	"os"
	"path/filepath"
	"testing"

	"legado-mygo/core/local/mobi"
	"legado-mygo/internal/mobitest"
)

func FuzzMOBIOpen(f *testing.F) {
	seeds := [][]byte{
		mobitest.BuildBytes(mobitest.Options{HTML: "<html><body><p>hello</p><mbp:pagebreak/><p>two</p></body></html>", Compression: 2, TrailingFlags: 3}),
		mobitest.BuildBytes(mobitest.Options{HTML: "<p>huff text ab ab ab</p>", Compression: 17480, HuffPhrases: []string{"huff text"}}),
		mobitest.BuildBytes(mobitest.Options{KF8: true, KF8Sections: []mobitest.KF8SectionSpec{{Parts: []string{"<p>a", "b</p>"}}}, Compression: 2}),
		mobitest.BuildBytes(mobitest.Options{Dual: true, HTML: "<p>kf6</p>", KF8Sections: []mobitest.KF8SectionSpec{{Parts: []string{"<p>k8", "tail</p>"}}}}),
		mobitest.BuildBytes(mobitest.Options{HTML: "<p>x</p>", Encryption: 1}),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 10 || len(data) > 4<<20 {
			return
		}
		p := filepath.Join(t.TempDir(), "f.mobi")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Skip()
		}
		b, err := mobi.Open(p)
		if err != nil {
			return
		}
		for i, ch := range b.Chapters() {
			if i >= 64 {
				break
			}
			_, _ = b.ChapterHTML(ch.Href, ch.NextHref, ch.Skip)
		}
		_, _ = b.Cover(1 << 20)
		_, _ = mobi.ResolveImageSrc("kindle:embed:0001")
		_, _ = b.ResolveImage("kindle:flow:0001")
	})
}
