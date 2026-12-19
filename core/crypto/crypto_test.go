package crypto

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"testing"
)

func TestDigestAndHMACVectors(t *testing.T) {
	// Independent OpenSSL vectors (same as Legado-iOS ScriptBridgeTests).
	plain := []byte("legado测试")
	if got := MD5(string(plain)); got != "47e4cbb30672c49dbff4a438d7009021" {
		t.Fatalf("MD5 = %s", got)
	}
	if got := MD5Short(string(plain)); got != "0672c49dbff4a438" {
		t.Fatalf("MD5Short = %s", got)
	}
	sha1Bytes, err := Digest("SHA-1", plain)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(sha1Bytes); got != "f1df782a7fb1e418344cd34a8c7b2187ae24d948" {
		t.Fatalf("SHA-1 = %s", got)
	}
	sha512Bytes, err := Digest("SHA512", plain)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.StdEncoding.EncodeToString(sha512Bytes); got != "2gZShxH+c7jzSFgJteLARl3gCBleYZ5xrQT6HF4ZUhlpJuRaM7rFpbZhvXd00/hOQ2mMPIZXW+RORwqBxLREAw==" {
		t.Fatalf("SHA512 = %s", got)
	}

	// Additional algorithms.
	for _, alg := range []string{"MD5", "SHA", "SHA-224", "SHA-256", "SHA-384", "SHA-512/224", "SHA-512/256"} {
		if b, err := Digest(alg, plain); err != nil || len(b) == 0 {
			t.Errorf("Digest(%q) failed: %v", alg, err)
		}
	}
	if _, err := Digest("UNKNOWN", plain); err == nil {
		t.Error("expected error for unknown digest")
	}

	h256, err := NewHMAC("HmacSHA256", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	h256.Write(plain)
	if got := hex.EncodeToString(h256.Sum(nil)); got != "2ca2a9ea243fcc6bb21c4c2e4bc11db81b0fe524893b4d1e35146ffd6f4811ab" {
		t.Fatalf("HmacSHA256 = %s", got)
	}

	hmd5, err := NewHMAC("HmacMD5", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	hmd5.Write(plain)
	if got := base64.StdEncoding.EncodeToString(hmd5.Sum(nil)); got != "wfogT9ZM5yDDnn+p4tAMQg==" {
		t.Fatalf("HmacMD5 = %s", got)
	}
	if _, err := NewHMAC("SHA256", []byte("secret")); err == nil {
		t.Error("expected error when HMAC prefix is missing")
	}
}

func TestSymmetricOpenSSLVectors(t *testing.T) {
	plain := []byte("legado测试")
	cases := []struct {
		name, alg, key, iv, wantB64, wantHex string
	}{
		{"AES-128-CBC-PKCS5", "AES/CBC/PKCS5Padding", "1234567890123456", "abcdefghijklmnop", "W6GjBq+LEYMtPw8eJqm22g==", ""},
		{"AES-128-ECB-PKCS7", "AES/ECB/PKCS7Padding", "1234567890123456", "", "uv2xViS/JMzYvFwtm9bzAQ==", ""},
		{"AES-default-ECB", "AES", "1234567890123456", "", "", "bafdb15624bf24ccd8bc5c2d9bd6f301"},
		{"AES-128-CTR", "AES/CTR/NoPadding", "1234567890123456", "abcdefghijklmnop", "kMgWOrNUugXDZyua", ""},
		{"AES-128-CBC-Zero", "AES/CBC/ZeroPadding", "1234567890123456", "abcdefghijklmnop", "krpSlho1GzsuPo8NpCJPyw==", ""},
		{"AES-256-CBC-PKCS5", "AES/CBC/PKCS5Padding", "12345678901234567890123456789012", "abcdefghijklmnop", "07c4kLV7n7p1DSXr3fSo1Q==", ""},
		{"DES-CBC-PKCS5", "DES/CBC/PKCS5Padding", "12345678", "87654321", "+6XU6fJTo4whGkeYZ5dnAA==", ""},
		{"3DES-ECB-PKCS5", "DESede/ECB/PKCS5Padding", "123456789012345678901234", "", "PL1zk6sFjY+08mEYAu3w7g==", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var iv []byte
			if tc.iv != "" {
				iv = []byte(tc.iv)
			}
			s, err := NewSymmetric(tc.alg, []byte(tc.key), iv)
			if err != nil {
				t.Fatal(err)
			}
			enc, err := s.Encrypt(plain)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantB64 != "" {
				if got := base64.StdEncoding.EncodeToString(enc); got != tc.wantB64 {
					t.Fatalf("encrypt base64 = %s, want %s", got, tc.wantB64)
				}
			}
			if tc.wantHex != "" {
				if got := hex.EncodeToString(enc); got != tc.wantHex {
					t.Fatalf("encrypt hex = %s, want %s", got, tc.wantHex)
				}
			}
			dec, err := s.Decrypt(enc)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(dec, plain) {
				t.Fatalf("decrypt = %q, want %q", dec, plain)
			}
		})
	}
}

func TestSymmetricModesAndErrors(t *testing.T) {
	key16 := []byte("1234567890123456")
	iv16 := []byte("abcdefghijklmnop")
	plain := []byte("Hello Legado 加密测试 1234567890")

	modes := []struct {
		alg string
		iv  []byte
	}{
		{"AES/OFB/PKCS5Padding", iv16},
		{"AES/CFB/PKCS5Padding", iv16},
		{"AES/CFB8/NoPadding", iv16},
		{"AES/GCM/NoPadding", []byte("123456789012")},
		{"AES/CBC/ISO10126Padding", iv16},
		{"AES/CBC/ISO7816-4Padding", iv16},
		{"RC4", nil},
	}
	for _, m := range modes {
		t.Run(m.alg, func(t *testing.T) {
			s, err := NewSymmetric(m.alg, key16, m.iv)
			if err != nil {
				t.Fatal(err)
			}
			enc, err := s.Encrypt(plain)
			if err != nil {
				t.Fatal(err)
			}
			dec, err := s.Decrypt(enc)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(dec, plain) {
				t.Fatalf("got %q, want %q", dec, plain)
			}
		})
	}

	// Wrong key length.
	if _, err := NewSymmetric("AES/CBC/PKCS5Padding", []byte("short"), iv16); err == nil {
		t.Error("expected error for short AES key")
	}
	// Wrong key on decrypt fails padding.
	s, _ := NewSymmetric("AES/CBC/PKCS5Padding", []byte("6543210987654321"), iv16)
	ct, _ := base64.StdEncoding.DecodeString("W6GjBq+LEYMtPw8eJqm22g==")
	if _, err := s.Decrypt(ct); err == nil {
		t.Error("expected padding error for wrong key")
	}
	// Decrypt CBC without IV errors.
	noIV, _ := NewSymmetric("AES/CBC/PKCS5Padding", key16, nil)
	if _, err := noIV.Decrypt(ct); err == nil {
		t.Error("expected error when decrypting CBC without IV")
	}
	// Bytes helper distinguishes hex vs base64.
	if b, err := Bytes("deadbeef"); err != nil || hex.EncodeToString(b) != "deadbeef" {
		t.Errorf("Bytes(hex) = %x, %v", b, err)
	}
	if b, err := Bytes("TGVnYWRv"); err != nil || string(b) != "Legado" {
		t.Errorf("Bytes(b64) = %q, %v", b, err)
	}
}

func TestRSAEncryptDecryptAndSignVerify(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	privB64 := []byte(base64.StdEncoding.EncodeToString(privDER))

	// Long message spans multiple RSA blocks.
	msg := bytes.Repeat([]byte("Legado多段RSA测试!"), 15)

	for _, alg := range []string{
		"RSA/ECB/PKCS1Padding",
		"RSA/ECB/OAEPPadding",
		"RSA/ECB/OAEPWithSHA-256AndMGF1Padding",
	} {
		t.Run(alg, func(t *testing.T) {
			a, err := NewAsymmetric(alg)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.SetPublicKey(pubPEM); err != nil {
				t.Fatal(err)
			}
			if err := a.SetPrivateKey(privB64); err != nil {
				t.Fatal(err)
			}
			enc, err := a.Encrypt(msg, true)
			if err != nil {
				t.Fatal(err)
			}
			dec, err := a.Decrypt(enc, false)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(dec, msg) {
				t.Fatalf("round-trip mismatch: got %q", dec)
			}
		})
	}

	// Private-key encrypt / public-key decrypt (PKCS1).
	a, _ := NewAsymmetric("RSA/ECB/PKCS1Padding")
	_ = a.SetPublicKey(pubDER)
	_ = a.SetPrivateKey(privDER)
	encPriv, err := a.Encrypt([]byte("private-side"), false)
	if err != nil {
		t.Fatal(err)
	}
	decPub, err := a.Decrypt(encPriv, true)
	if err != nil || string(decPub) != "private-side" {
		t.Fatalf("private->public failed: %q, %v", decPub, err)
	}

	// Auto-generated key pair when none set (matches Hutool).
	auto, _ := NewAsymmetric("RSA")
	c, err := auto.Encrypt([]byte("auto"), true)
	if err != nil {
		t.Fatal(err)
	}
	p, err := auto.Decrypt(c, false)
	if err != nil || string(p) != "auto" {
		t.Fatalf("auto keypair failed: %q, %v", p, err)
	}

	// RSA Signatures.
	for _, alg := range []string{"MD5withRSA", "SHA1withRSA", "SHA256withRSA", "SHA512withRSA"} {
		t.Run(alg, func(t *testing.T) {
			s, err := NewSigner(alg)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetPrivateKey(privDER); err != nil {
				t.Fatal(err)
			}
			if err := s.SetPublicKey(pubDER); err != nil {
				t.Fatal(err)
			}
			sig, err := s.Sign(msg)
			if err != nil {
				t.Fatal(err)
			}
			ok, err := s.Verify(msg, sig)
			if err != nil || !ok {
				t.Fatalf("verify failed: ok=%v err=%v", ok, err)
			}
			tampered, _ := s.Verify([]byte("tampered"), sig)
			if tampered {
				t.Fatal("tampered message verified as true")
			}
		})
	}

	// ECDSA Signature.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecPrivDER, _ := x509.MarshalECPrivateKey(ecKey)
	ecPubDER, _ := x509.MarshalPKIXPublicKey(&ecKey.PublicKey)
	ecSigner, err := NewSigner("SHA256withECDSA")
	if err != nil {
		t.Fatal(err)
	}
	_ = ecSigner.SetPrivateKey(ecPrivDER)
	_ = ecSigner.SetPublicKey(ecPubDER)
	sig, err := ecSigner.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := ecSigner.Verify(msg, sig); err != nil || !ok {
		t.Fatalf("ECDSA verify failed: ok=%v err=%v", ok, err)
	}
}
