package crypto

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"strings"

	"legado-mygo/core/text"
)

// Asymmetric is RSA with the keys that were set. Go's own package refuses the
// short keys that some sites still use, so the arithmetic is done here.
type Asymmetric struct {
	padding string
	oaep    string // hash name, "" for PKCS#1 v1.5
	pub     *rsa.PublicKey
	priv    *rsa.PrivateKey
}

// NewAsymmetric reads a name such as "RSA/ECB/PKCS1Padding". Without keys a
// new pair is made, as hutool does, when one is first needed.
func NewAsymmetric(transformation string) (*Asymmetric, error) {
	p := strings.Split(strings.ToUpper(transformation), "/")
	if p[0] != "RSA" {
		return nil, fmt.Errorf("不支持的非对称算法：%s", transformation)
	}
	a := &Asymmetric{padding: "PKCS1PADDING"}
	if len(p) == 3 {
		a.padding = p[2]
	}
	switch {
	case a.padding == "PKCS1PADDING", a.padding == "NOPADDING":
	case a.padding == "OAEPPADDING":
		a.oaep = "SHA1"
	case strings.HasPrefix(a.padding, "OAEPWITH") && strings.HasSuffix(a.padding, "ANDMGF1PADDING"):
		a.oaep = strings.TrimSuffix(strings.TrimPrefix(a.padding, "OAEPWITH"), "ANDMGF1PADDING")
		if _, err := hasher(a.oaep); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("不支持的填充方式：%s", transformation)
	}
	return a, nil
}

// der accepts DER, PEM, or base64 of DER.
func der(b []byte) []byte {
	if p, _ := pem.Decode(b); p != nil {
		return p.Bytes
	}
	if len(b) > 0 && b[0] != 0x30 {
		if d, err := text.Base64Decode(string(b)); err == nil {
			return d
		}
	}
	return b
}

func publicKey(b []byte) (any, error) {
	b = der(b)
	if k, err := x509.ParsePKIXPublicKey(b); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS1PublicKey(b)
	if err != nil {
		return nil, errors.New("公钥格式不对")
	}
	return k, nil
}

func privateKey(b []byte) (any, error) {
	b = der(b)
	if k, err := x509.ParsePKCS8PrivateKey(b); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(b); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(b); err == nil {
		return k, nil
	}
	return nil, errors.New("私钥格式不对")
}

func (a *Asymmetric) SetPublicKey(b []byte) error {
	k, err := publicKey(b)
	if err != nil {
		return err
	}
	var ok bool
	if a.pub, ok = k.(*rsa.PublicKey); !ok {
		return errors.New("不是 RSA 公钥")
	}
	return nil
}

func (a *Asymmetric) SetPrivateKey(b []byte) error {
	k, err := privateKey(b)
	if err != nil {
		return err
	}
	var ok bool
	if a.priv, ok = k.(*rsa.PrivateKey); !ok {
		return errors.New("不是 RSA 私钥")
	}
	return nil
}

// exponent returns modulus and exponent of the key in use.
func (a *Asymmetric) exponent(public bool) (n, e *big.Int, err error) {
	if a.pub == nil && a.priv == nil {
		k, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			return nil, nil, err
		}
		a.priv, a.pub = k, &k.PublicKey
	}
	if public {
		if a.pub == nil {
			return nil, nil, errors.New("没有设置公钥")
		}
		return a.pub.N, big.NewInt(int64(a.pub.E)), nil
	}
	if a.priv == nil {
		return nil, nil, errors.New("没有设置私钥")
	}
	return a.priv.N, a.priv.D, nil
}

func power(m []byte, n, e *big.Int) ([]byte, error) {
	x := new(big.Int).SetBytes(m)
	if x.Cmp(n) >= 0 {
		return nil, errors.New("数据对这个 RSA 密钥来说太大")
	}
	return x.Exp(x, e, n).FillBytes(make([]byte, (n.BitLen()+7)/8)), nil
}

// Encrypt works in pieces when the data is longer than the key allows.
func (a *Asymmetric) Encrypt(data []byte, public bool) ([]byte, error) {
	n, e, err := a.exponent(public)
	if err != nil {
		return nil, err
	}
	k := (n.BitLen() + 7) / 8
	room := k - 11
	if a.oaep != "" {
		h, _ := NewHash(a.oaep)
		room = k - 2*h.Size() - 2
	} else if a.padding == "NOPADDING" {
		room = k
	}
	if room <= 0 {
		return nil, errors.New("RSA 密钥太短")
	}
	var out []byte
	for first := true; first || len(data) > 0; first = false {
		part := data[:min(room, len(data))]
		data = data[len(part):]
		m, err := a.pad(part, k, public)
		if err != nil {
			return nil, err
		}
		c, err := power(m, n, e)
		if err != nil {
			return nil, err
		}
		out = append(out, c...)
	}
	return out, nil
}

func (a *Asymmetric) pad(part []byte, k int, public bool) ([]byte, error) {
	if a.padding == "NOPADDING" {
		return part, nil
	}
	if a.oaep != "" {
		h, _ := NewHash(a.oaep)
		hl := h.Size()
		db := make([]byte, k-hl-1)
		copy(db, h.Sum(nil))
		db[len(db)-len(part)-1] = 1
		copy(db[len(db)-len(part):], part)
		seed := make([]byte, hl)
		if _, err := rand.Read(seed); err != nil {
			return nil, err
		}
		mask(db, seed, a.mgf())
		mask(seed, db, a.mgf())
		return append(append([]byte{0}, seed...), db...), nil
	}
	m := make([]byte, k)
	m[1] = 2
	fill := m[2 : k-len(part)-1]
	if !public {
		m[1] = 1
		for i := range fill {
			fill[i] = 0xff
		}
	} else if err := nonZero(fill); err != nil {
		return nil, err
	}
	copy(m[k-len(part):], part)
	return m, nil
}

func nonZero(b []byte) error {
	if _, err := rand.Read(b); err != nil {
		return err
	}
	for i := range b {
		for b[i] == 0 {
			if _, err := rand.Read(b[i : i+1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// mgf: Java keeps SHA-1 for the mask even when the main hash is SHA-256.
func (a *Asymmetric) mgf() hash.Hash { h, _ := NewHash("SHA1"); return h }

func mask(out, seed []byte, h hash.Hash) {
	for i, done := 0, 0; done < len(out); i++ {
		h.Reset()
		h.Write(seed)
		h.Write([]byte{byte(i >> 24), byte(i >> 16), byte(i >> 8), byte(i)})
		for _, x := range h.Sum(nil) {
			if done < len(out) {
				out[done] ^= x
				done++
			}
		}
	}
}

func (a *Asymmetric) Decrypt(data []byte, public bool) ([]byte, error) {
	n, e, err := a.exponent(public)
	if err != nil {
		return nil, err
	}
	k := (n.BitLen() + 7) / 8
	var out []byte
	for len(data) > 0 {
		part := data[:min(k, len(data))]
		data = data[len(part):]
		m, err := power(part, n, e)
		if err != nil {
			return nil, err
		}
		p, err := a.unpad(m)
		if err != nil {
			return nil, err
		}
		out = append(out, p...)
	}
	return out, nil
}

var errRSA = errors.New("RSA 解密失败：密钥或填充方式不对")

func (a *Asymmetric) unpad(m []byte) ([]byte, error) {
	if a.padding == "NOPADDING" {
		return m, nil
	}
	if a.oaep != "" {
		h, _ := NewHash(a.oaep)
		hl := h.Size()
		if len(m) < 2*hl+2 || m[0] != 0 {
			return nil, errRSA
		}
		seed, db := m[1:1+hl], m[1+hl:]
		mask(seed, db, a.mgf())
		mask(db, seed, a.mgf())
		if !bytes.Equal(db[:hl], h.Sum(nil)) {
			return nil, errRSA
		}
		rest := bytes.TrimLeft(db[hl:], "\x00")
		if len(rest) == 0 || rest[0] != 1 {
			return nil, errRSA
		}
		return rest[1:], nil
	}
	if len(m) < 11 || m[0] != 0 || m[1] != 1 && m[1] != 2 {
		return nil, errRSA
	}
	i := bytes.IndexByte(m[2:], 0)
	if i < 8 {
		return nil, errRSA
	}
	return m[i+3:], nil
}

// Signer signs and checks with names such as "SHA256withRSA".
type Signer struct {
	hash crypto.Hash
	ec   bool
	pub  any
	priv any
}

func NewSigner(algorithm string) (*Signer, error) {
	h, k, ok := strings.Cut(strings.ToUpper(algorithm), "WITH")
	s := &Signer{ec: k == "ECDSA"}
	switch strings.ReplaceAll(h, "-", "") {
	case "MD5":
		s.hash = crypto.MD5
	case "SHA1":
		s.hash = crypto.SHA1
	case "SHA224":
		s.hash = crypto.SHA224
	case "SHA256":
		s.hash = crypto.SHA256
	case "SHA384":
		s.hash = crypto.SHA384
	case "SHA512":
		s.hash = crypto.SHA512
	}
	if !ok || s.hash == 0 || k != "RSA" && k != "ECDSA" {
		return nil, fmt.Errorf("不支持的签名算法：%s", algorithm)
	}
	return s, nil
}

func (s *Signer) SetPublicKey(b []byte) (err error)  { s.pub, err = publicKey(b); return }
func (s *Signer) SetPrivateKey(b []byte) (err error) { s.priv, err = privateKey(b); return }

func (s *Signer) sum(data []byte) []byte {
	h := s.hash.New()
	h.Write(data)
	return h.Sum(nil)
}

// DigestInfo headers of PKCS#1 v1.5.
var digestInfo = map[crypto.Hash]string{
	crypto.MD5:    "\x30\x20\x30\x0c\x06\x08\x2a\x86\x48\x86\xf7\x0d\x02\x05\x05\x00\x04\x10",
	crypto.SHA1:   "\x30\x21\x30\x09\x06\x05\x2b\x0e\x03\x02\x1a\x05\x00\x04\x14",
	crypto.SHA224: "\x30\x2d\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x04\x05\x00\x04\x1c",
	crypto.SHA256: "\x30\x31\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x01\x05\x00\x04\x20",
	crypto.SHA384: "\x30\x41\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x02\x05\x00\x04\x30",
	crypto.SHA512: "\x30\x51\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x03\x05\x00\x04\x40",
}

func (s *Signer) Sign(data []byte) ([]byte, error) {
	switch k := s.priv.(type) {
	case *rsa.PrivateKey:
		a := &Asymmetric{padding: "PKCS1PADDING", priv: k}
		info := append([]byte(digestInfo[s.hash]), s.sum(data)...)
		if len(info)+11 > k.Size() {
			return nil, errors.New("RSA 密钥太短")
		}
		return a.Encrypt(info, false)
	case *ecdsa.PrivateKey:
		return ecdsa.SignASN1(rand.Reader, k, s.sum(data))
	}
	return nil, errors.New("没有设置私钥")
}

func (s *Signer) Verify(data, sig []byte) (bool, error) {
	switch k := s.pub.(type) {
	case *rsa.PublicKey:
		a := &Asymmetric{padding: "PKCS1PADDING", pub: k}
		got, err := a.Decrypt(sig, true)
		return err == nil && bytes.Equal(got, append([]byte(digestInfo[s.hash]), s.sum(data)...)), nil
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, s.sum(data), sig), nil
	}
	return false, errors.New("没有设置公钥")
}
