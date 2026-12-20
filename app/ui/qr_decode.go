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
)

const maxQRImagePixels = 64_000_000

func decodeQRFromFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取二维码图片失败：%w", err)
	}
	return decodeQRFromBytes(data)
}

func decodeQRFromBytes(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("图片内容为空")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("无法读取图片，请确认是有效的 PNG、JPEG、WebP 或 GIF 文件")
	}
	b := img.Bounds()
	if b.Empty() {
		return "", fmt.Errorf("图片尺寸为空")
	}
	if b.Dx()*b.Dy() > maxQRImagePixels {
		return "", fmt.Errorf("图片尺寸过大，无法识别二维码")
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
	return "", fmt.Errorf("未在图片中找到二维码")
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
