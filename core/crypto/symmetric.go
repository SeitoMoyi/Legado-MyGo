// Package crypto does what book sources ask of hutool and javax.crypto. The
// choice of algorithm belongs to the web site; none of it protects this
// program's own data.
package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/rand"
	"crypto/rc4"
	"errors"
	"fmt"
	"strings"

	"legado-mygo/core/text"
)

// Symmetric is a block cipher with its mode, padding, key and IV, named as in
// Java: "AES/CBC/PKCS5Padding".
type Symmetric struct {
	alg, mode, padding string
	key, iv            []byte
	IVSet              bool
}

// NewSymmetric checks the name and the key. A nil key means a random one.
func NewSymmetric(transformation string, key, iv []byte) (*Symmetric, error) {
	p := strings.Split(strings.ToUpper(strings.TrimSpace(transformation)), "/")
	s := &Symmetric{alg: p[0], mode: "ECB", padding: "PKCS5PADDING", iv: iv, IVSet: len(iv) > 0}
	if len(p) == 3 {
		s.mode, s.padding = p[1], p[2]
	} else if len(p) != 1 {
		return nil, fmt.Errorf("加密算法写法有误：%s", transformation)
	}
	size, want := 0, ""
	switch s.alg {
	case "AES":
		size, want = 16, "16、24 或 32"
	case "DES":
		size, want = 8, "至少 8"
	case "DESEDE", "TRIPLEDES":
		s.alg = "DESEDE"
		size, want = 24, "至少 24"
	case "RC4", "ARCFOUR":
		s.alg = "RC4"
		size = 16
	default:
		return nil, fmt.Errorf("不支持的加密算法：%s", transformation)
	}
	if key == nil {
		key = make([]byte, size)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
	}
	s.key = key
	switch {
	case s.alg == "AES" && len(key) != 16 && len(key) != 24 && len(key) != 32,
		s.alg != "AES" && s.alg != "RC4" && len(key) < size,
		len(key) == 0:
		return nil, fmt.Errorf("%s 的密钥应为 %s 字节，实际 %d 字节", s.alg, want, len(key))
	}
	if s.alg == "DES" || s.alg == "DESEDE" {
		s.key = key[:size]
	}
	return s, nil
}

// SetIV changes the IV.
func (s *Symmetric) SetIV(iv []byte) { s.iv, s.IVSet = iv, true }

func (s *Symmetric) block() (cipher.Block, error) {
	switch s.alg {
	case "AES":
		return aes.NewCipher(s.key)
	case "DES":
		return des.NewCipher(s.key)
	}
	return des.NewTripleDESCipher(s.key)
}

func (s *Symmetric) pad(b []byte, size int) ([]byte, error) {
	n := size - len(b)%size
	b = bytes.Clone(b)
	switch s.padding {
	case "PKCS5PADDING", "PKCS7PADDING":
		return append(b, bytes.Repeat([]byte{byte(n)}, n)...), nil
	case "ZEROPADDING", "ZEROBYTEPADDING":
		if n == size {
			return b, nil
		}
		return append(b, make([]byte, n)...), nil
	case "ISO10126PADDING", "X9.23PADDING":
		return append(append(b, make([]byte, n-1)...), byte(n)), nil
	case "ISO7816-4PADDING":
		return append(append(b, 0x80), make([]byte, n-1)...), nil
	case "NOPADDING":
		if n != size {
			return nil, fmt.Errorf("NoPadding 的数据长度必须是 %d 的倍数，实际 %d", size, len(b))
		}
		return b, nil
	}
	return nil, fmt.Errorf("不支持的填充方式：%s", s.padding)
}

var errPadding = errors.New("解密失败：填充不对，密钥或 IV 可能有误")

func (s *Symmetric) unpad(b []byte, size int) ([]byte, error) {
	switch s.padding {
	case "NOPADDING":
		return b, nil
	case "ZEROPADDING", "ZEROBYTEPADDING":
		return bytes.TrimRight(b, "\x00"), nil
	case "PKCS5PADDING", "PKCS7PADDING", "ISO10126PADDING", "X9.23PADDING":
		if len(b) == 0 {
			return b, nil
		}
		n := int(b[len(b)-1])
		if n == 0 || n > size || n > len(b) {
			return nil, errPadding
		}
		if strings.HasPrefix(s.padding, "PKCS") {
			for _, c := range b[len(b)-n:] {
				if int(c) != n {
					return nil, errPadding
				}
			}
		}
		return b[:len(b)-n], nil
	case "ISO7816-4PADDING":
		i := bytes.LastIndexByte(b, 0x80)
		if i < 0 {
			return nil, errPadding
		}
		return b[:i], nil
	}
	return nil, fmt.Errorf("不支持的填充方式：%s", s.padding)
}

func (s *Symmetric) vector(size int, encrypt bool) ([]byte, error) {
	if s.mode == "ECB" {
		return nil, nil
	}
	if !s.IVSet {
		if !encrypt {
			return nil, fmt.Errorf("%s 模式解密需要 IV", s.mode)
		}
		iv := make([]byte, size)
		if _, err := rand.Read(iv); err != nil {
			return nil, err
		}
		s.SetIV(iv)
	}
	if len(s.iv) != size && s.mode != "GCM" {
		return nil, fmt.Errorf("IV 应为 %d 字节，实际 %d 字节", size, len(s.iv))
	}
	return s.iv, nil
}

func (s *Symmetric) run(data []byte, encrypt bool) ([]byte, error) {
	if s.alg == "RC4" {
		c, err := rc4.NewCipher(s.key)
		if err != nil {
			return nil, err
		}
		out := make([]byte, len(data))
		c.XORKeyStream(out, data)
		return out, nil
	}
	b, err := s.block()
	if err != nil {
		return nil, err
	}
	size := b.BlockSize()
	ivSize := size
	if s.mode == "GCM" {
		ivSize = 12
	}
	iv, err := s.vector(ivSize, encrypt)
	if err != nil {
		return nil, err
	}
	var stream cipher.Stream
	switch s.mode {
	case "CTR":
		stream = cipher.NewCTR(b, iv)
	case "OFB", "OFB128":
		stream = cipher.NewOFB(b, iv) //nolint:staticcheck // the site chose it
	case "CFB", "CFB128":
		if encrypt {
			stream = cipher.NewCFBEncrypter(b, iv) //nolint:staticcheck
		} else {
			stream = cipher.NewCFBDecrypter(b, iv) //nolint:staticcheck
		}
	case "CFB8":
		return s.cfb8(b, iv, data, encrypt)
	case "GCM":
		g, err := cipher.NewGCMWithNonceSize(b, len(iv))
		if err != nil {
			return nil, err
		}
		if encrypt {
			return g.Seal(nil, iv, data, nil), nil
		}
		return g.Open(nil, iv, data, nil)
	}
	if stream != nil {
		if encrypt && s.mode != "CTR" {
			if s.padding != "NOPADDING" { // a stream needs no whole blocks
				if data, err = s.pad(data, size); err != nil {
					return nil, err
				}
			}
		}
		out := make([]byte, len(data))
		stream.XORKeyStream(out, data)
		if !encrypt && s.mode != "CTR" {
			return s.unpad(out, size)
		}
		return out, nil
	}
	if s.mode != "ECB" && s.mode != "CBC" {
		return nil, fmt.Errorf("不支持的加密模式：%s", s.mode)
	}
	if encrypt {
		if data, err = s.pad(data, size); err != nil {
			return nil, err
		}
	} else if len(data)%size != 0 {
		return nil, fmt.Errorf("密文长度必须是 %d 的倍数，实际 %d", size, len(data))
	}
	out := make([]byte, len(data))
	switch {
	case s.mode == "CBC" && encrypt:
		cipher.NewCBCEncrypter(b, iv).CryptBlocks(out, data)
	case s.mode == "CBC":
		cipher.NewCBCDecrypter(b, iv).CryptBlocks(out, data)
	default:
		for i := 0; i < len(data); i += size {
			if encrypt {
				b.Encrypt(out[i:], data[i:])
			} else {
				b.Decrypt(out[i:], data[i:])
			}
		}
	}
	if encrypt {
		return out, nil
	}
	return s.unpad(out, size)
}

func (s *Symmetric) cfb8(b cipher.Block, iv, data []byte, encrypt bool) ([]byte, error) {
	reg, tmp := bytes.Clone(iv), make([]byte, b.BlockSize())
	out := make([]byte, len(data))
	for i, c := range data {
		b.Encrypt(tmp, reg)
		out[i] = c ^ tmp[0]
		next := c
		if encrypt {
			next = out[i]
		}
		reg = append(reg[1:], next)
	}
	return out, nil
}

func (s *Symmetric) Encrypt(data []byte) ([]byte, error) { return s.run(data, true) }
func (s *Symmetric) Decrypt(data []byte) ([]byte, error) { return s.run(data, false) }

// Bytes reads encrypted text: hexadecimal if it is all hexadecimal digits,
// else base64.
func Bytes(s string) ([]byte, error) {
	if text.IsHex(s) {
		return text.HexDecode(s)
	}
	return text.Base64Decode(s)
}
