package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	_ "golang.org/x/image/webp"

	"legado-mygo/locales"
)

const maxQRImagePixels = 64_000_000

func decodeQRFromFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s%w", locales.QrReadImageFailedPrefix(), err)
	}
	return decodeQRFromBytes(data)
}

func decodeQRFromBytes(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%s", locales.QrImageEmpty())
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("%s", locales.QrImageDecodeFailed())
	}
	b := img.Bounds()
	if b.Empty() {
		return "", fmt.Errorf("%s", locales.QrImageEmptySize())
	}
	if b.Dx()*b.Dy() > maxQRImagePixels {
		return "", fmt.Errorf("%s", locales.QrImageTooLarge())
	}
	reader := qrcode.NewQRCodeReader()
	src := gozxing.NewLuminanceSourceFromImage(img)
	if text, ok := decodeQRLuminance(reader, src); ok {
		return text, nil
	}
	cur := src
	for i := 0; i < 3 && cur.IsRotateSupported(); i++ {
		next, err := cur.RotateCounterClockwise()
		if err != nil {
			break
		}
		cur = next
		if text, ok := decodeQRLuminance(reader, cur); ok {
			return text, nil
		}
	}
	return "", fmt.Errorf("%s", locales.QrNotFound())
}

func decodeQRLuminance(reader gozxing.Reader, src gozxing.LuminanceSource) (string, bool) {
	for _, variant := range []gozxing.LuminanceSource{src, src.Invert()} {
		bitmap, err := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(variant))
		if err != nil {
			continue
		}
		res, err := reader.Decode(bitmap, nil)
		if err != nil {
			continue
		}
		text := res.GetText()
		if strings.TrimSpace(text) == "" {
			continue
		}
		return text, true
	}
	return "", false
}
