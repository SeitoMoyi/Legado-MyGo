package crypto

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"
)

func hasher(name string) (func() hash.Hash, error) {
	switch strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(name)), "-", "") {
	case "MD5":
		return md5.New, nil
	case "SHA", "SHA1":
		return sha1.New, nil
	case "SHA224":
		return sha256.New224, nil
	case "SHA256":
		return sha256.New, nil
	case "SHA384":
		return sha512.New384, nil
	case "SHA512":
		return sha512.New, nil
	case "SHA512/224":
		return sha512.New512_224, nil
	case "SHA512/256":
		return sha512.New512_256, nil
	}
	return nil, fmt.Errorf("不支持的摘要算法：%s", name)
}

// NewHash makes a hash by its Java name.
func NewHash(name string) (hash.Hash, error) {
	f, err := hasher(name)
	if err != nil {
		return nil, err
	}
	return f(), nil
}

// Digest hashes data.
func Digest(name string, data []byte) ([]byte, error) {
	h, err := NewHash(name)
	if err != nil {
		return nil, err
	}
	h.Write(data)
	return h.Sum(nil), nil
}

// NewHMAC makes a keyed hash from a name such as "HmacSHA256".
func NewHMAC(name string, key []byte) (hash.Hash, error) {
	n := strings.ToUpper(strings.TrimSpace(name))
	if !strings.HasPrefix(n, "HMAC") {
		return nil, fmt.Errorf("不支持的 HMAC 算法：%s", name)
	}
	f, err := hasher(strings.TrimPrefix(n, "HMAC"))
	if err != nil {
		return nil, err
	}
	return hmac.New(f, key), nil
}

// MD5 and MD5Short are the hex digest and its middle 16 digits.
func MD5(s string) string {
	b := md5.Sum([]byte(s))
	return hex.EncodeToString(b[:])
}

func MD5Short(s string) string { return MD5(s)[8:24] }
