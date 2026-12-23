package export

import (
	"bufio"
	"context"
	"io"
	"strings"

	"legado-mygo/core/model"
)

// WriteTXT streams a whole-book or selected-chapter TXT to w in the chosen
// charset. Memory use is bounded by one chapter, not the book.
func WriteTXT(ctx context.Context, w io.Writer, b *model.Book, chapters []*model.Chapter, opts Options, deps Deps) error {
	cw, closeEnc, err := charsetStream(w, opts.Charset)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(cw)
	if _, err := bw.WriteString(txtHeader(b)); err != nil {
		return err
	}
	indent := paragraphIndent(opts)
	for i, ch := range chapters {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := chapterRaw(b, ch, deps)
		if err != nil {
			return err
		}
		title, lines, err := processChapter(ctx, b, ch, raw, opts, deps)
		if err != nil {
			return err
		}
		var sb strings.Builder
		if !opts.NoChapterName && title != "" {
			sb.WriteString(title)
		}
		for _, ln := range lines {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(indent)
			sb.WriteString(ln)
		}
		if _, err := bw.WriteString("\n\n" + sb.String()); err != nil {
			return err
		}
		if deps.Progress != nil {
			deps.Progress(i+1, len(chapters))
		}
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	return closeEnc()
}
