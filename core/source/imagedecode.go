package source

import (
	"context"
	"errors"
	"strings"

	"github.com/dop251/goja"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/script"
)

// DecodeImage runs a source's image decoding script over image bytes, as
// ImageUtils.decode does on Android. isCover selects coverDecodeJs; otherwise
// ruleContent.imageDecode runs. A blank script returns data unchanged. A
// failing script is logged to the debug log and returns an error.
func (e *Engine) DecodeImage(ctx context.Context, src *model.BookSource, book *model.Book, isCover bool, imageURL string, data []byte) ([]byte, error) {
	if src == nil {
		return data, nil
	}
	code := src.CoverDecodeJS
	if !isCover {
		code = src.ContentRule().ImageDecode
	}
	if strings.TrimSpace(code) == "" || e == nil {
		return data, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Pictures load by themselves while the user scrolls: their scripts must
	// not open a verification or login window.
	ctx = host.WithSilent(ctx)
	t := e.task(ctx, src)
	out, err := sourceOf(t).evalJS(code, map[string]any{
		"book":   bookOf(t, book),
		"result": data,
		"src":    imageURL,
	})
	if err != nil {
		if ctx.Err() == nil {
			e.message(src.URL, imageURL+"解密错误: "+err.Error(), StateError)
		}
		return nil, err
	}
	rt, err := t.js()
	if err != nil {
		return nil, err
	}
	b, ok := decodeResultBytes(rt, out)
	if !ok {
		err := errors.New("图片解密规则返回的不是字节数组")
		if ctx.Err() == nil {
			e.message(src.URL, imageURL+"解密错误: "+err.Error(), StateError)
		}
		return nil, err
	}
	return b, nil
}

func decodeResultBytes(rt *script.Runtime, v any) ([]byte, bool) {
	switch x := v.(type) {
	case []byte:
		return x, true
	case goja.ArrayBuffer:
		return x.Bytes(), true
	case []any:
		return listToImageBytes(x)
	case script.List:
		return listToImageBytes([]any(x))
	case *goja.Object:
		if items, ok := rt.List(x); ok {
			return listToImageBytes(items)
		}
		if b, ok := x.Export().([]byte); ok {
			return b, true
		}
	}
	return nil, false
}

func listToImageBytes(items []any) ([]byte, bool) {
	out := make([]byte, len(items))
	for i, it := range items {
		switch n := it.(type) {
		case int:
			out[i] = byte(n)
		case int64:
			out[i] = byte(n)
		case float64:
			out[i] = byte(int64(n))
		default:
			return nil, false
		}
	}
	return out, true
}
