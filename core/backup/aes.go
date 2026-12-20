package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

func backupAESKey(password string) []byte {
	sum := md5.Sum([]byte(password))
	// Android BackupAES takes the first 16 ASCII bytes of the lowercase MD5 hex string.
	hexStr := hex.EncodeToString(sum[:])
	return []byte(hexStr[:16])
}

// EncryptBackupAES encrypts plaintext the same way Android's BackupAES does
// (AES-128/ECB/PKCS7Padding, Base64-encoded).
func EncryptBackupAES(plaintext, password string) (string, error) {
	block, err := aes.NewCipher(backupAESKey(password))
	if err != nil {
		return "", err
	}
	src := pkcs7Pad([]byte(plaintext), block.BlockSize())
	dst := make([]byte, len(src))
	for i := 0; i < len(src); i += block.BlockSize() {
		block.Encrypt(dst[i:i+block.BlockSize()], src[i:i+block.BlockSize()])
	}
	return base64.StdEncoding.EncodeToString(dst), nil
}

// DecryptBackupAES decrypts a Base64 payload produced by Android's BackupAES.
func DecryptBackupAES(ciphertext, password string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", fmt.Errorf("解密失败：密文不是有效的 Base64")
	}
	block, err := aes.NewCipher(backupAESKey(password))
	if err != nil {
		return "", err
	}
	bs := block.BlockSize()
	if len(raw) == 0 || len(raw)%bs != 0 {
		return "", errors.New("解密失败：密文长度无效")
	}
	dst := make([]byte, len(raw))
	for i := 0; i < len(raw); i += bs {
		block.Decrypt(dst[i:i+bs], raw[i:i+bs])
	}
	plain, err := pkcs7Unpad(dst, bs)
	if err != nil {
		return "", errors.New("解密失败：密码不正确或密文已损坏")
	}
	return string(plain), nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	pad := blockSize - len(data)%blockSize
	return append(data, bytes.Repeat([]byte{byte(pad)}, pad)...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("invalid padding size")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > blockSize || pad > len(data) {
		return nil, errors.New("invalid padding byte")
	}
	for _, b := range data[len(data)-pad:] {
		if int(b) != pad {
			return nil, errors.New("invalid padding byte")
		}
	}
	return data[:len(data)-pad], nil
}
