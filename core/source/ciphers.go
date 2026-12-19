package source

import (
	"encoding/hex"

	"legado-mygo/core/crypto"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

type symmetric struct{ *crypto.Symmetric }

func (symmetric) JavaClass() *script.Class { return symmetricClass }

func newSymmetric(c *script.Call, name string, key, iv []byte) symmetric {
	s, err := crypto.NewSymmetric(name, key, iv)
	c.Check(err)
	return symmetric{s}
}

func (s symmetric) encrypt(c *script.Call, data []byte) []byte {
	b, err := s.Encrypt(data)
	c.Check(err)
	return b
}

// decrypt reads a string as hex or base64, and bytes as they are.
func (s symmetric) decrypt(c *script.Call, v any) []byte {
	b, ok := v.([]byte)
	if !ok {
		var err error
		b, err = crypto.Bytes(toText(v))
		c.Check(err)
	}
	b, err := s.Decrypt(b)
	c.Check(err)
	return b
}

func base64Of(b []byte) string { return text.Base64Encode(b, text.Base64NoWrap) }

func sy(c *script.Call) symmetric { return c.This.(symmetric) }

var symmetricClass = &script.Class{Name: "cn.hutool.crypto.symmetric.SymmetricCrypto", Methods: map[string]script.Method{
	"setIv":         func(c *script.Call) any { sy(c).SetIV(c.Bytes(0)); return c.This },
	"encrypt":       func(c *script.Call) any { return sy(c).encrypt(c, c.Bytes(0)) },
	"encryptBase64": func(c *script.Call) any { return base64Of(sy(c).encrypt(c, c.Bytes(0))) },
	"encryptHex":    func(c *script.Call) any { return hex.EncodeToString(sy(c).encrypt(c, c.Bytes(0))) },
	"decrypt":       func(c *script.Call) any { return sy(c).decrypt(c, c.Any(0)) },
	"decryptStr":    func(c *script.Call) any { return cs(c, 1).Decode(sy(c).decrypt(c, c.Any(0))) },
}}

type asymmetric struct{ *crypto.Asymmetric }

func (asymmetric) JavaClass() *script.Class { return asymmetricClass }

func as(c *script.Call) asymmetric { return c.This.(asymmetric) }

func (a asymmetric) encrypt(c *script.Call) []byte {
	b, err := a.Encrypt(c.Bytes(0), c.Bool(1, true))
	c.Check(err)
	return b
}

func (a asymmetric) decrypt(c *script.Call) []byte {
	b, ok := c.Any(0).([]byte)
	if !ok {
		var err error
		b, err = crypto.Bytes(c.Str(0))
		c.Check(err)
	}
	b, err := a.Decrypt(b, c.Bool(1, true))
	c.Check(err)
	return b
}

var asymmetricClass = &script.Class{Name: "io.legado.app.help.crypto.AsymmetricCrypto", Methods: map[string]script.Method{
	"setPublicKey":  func(c *script.Call) any { c.Check(as(c).SetPublicKey(c.Bytes(0))); return c.This },
	"setPrivateKey": func(c *script.Call) any { c.Check(as(c).SetPrivateKey(c.Bytes(0))); return c.This },
	"encrypt":       func(c *script.Call) any { return as(c).encrypt(c) },
	"encryptHex":    func(c *script.Call) any { return hex.EncodeToString(as(c).encrypt(c)) },
	"encryptBase64": func(c *script.Call) any { return base64Of(as(c).encrypt(c)) },
	"decrypt":       func(c *script.Call) any { return as(c).decrypt(c) },
	"decryptStr":    func(c *script.Call) any { return text.UTF8.Decode(as(c).decrypt(c)) },
}}

type signer struct{ *crypto.Signer }

func (signer) JavaClass() *script.Class { return signClass }

func sg(c *script.Call) signer { return c.This.(signer) }

func (s signer) sign(c *script.Call) []byte {
	b, err := s.Sign(c.Bytes(0))
	c.Check(err)
	return b
}

var signClass = &script.Class{Name: "io.legado.app.help.crypto.Sign", Methods: map[string]script.Method{
	"setPublicKey":  func(c *script.Call) any { c.Check(sg(c).SetPublicKey(c.Bytes(0))); return c.This },
	"setPrivateKey": func(c *script.Call) any { c.Check(sg(c).SetPrivateKey(c.Bytes(0))); return c.This },
	"sign":          func(c *script.Call) any { return sg(c).sign(c) },
	"signHex":       func(c *script.Call) any { return hex.EncodeToString(sg(c).sign(c)) },
	"verify": func(c *script.Call) any {
		ok, err := sg(c).Verify(c.Bytes(0), c.Bytes(1))
		c.Check(err)
		return ok
	},
}}

func init() {
	m := extensions.Methods
	m["createSymmetricCrypto"] = func(c *script.Call) any {
		var iv []byte
		if c.Len() > 2 {
			iv = c.Bytes(2)
		}
		return newSymmetric(c, c.Str(0), c.Bytes(1), iv)
	}
	m["createAsymmetricCrypto"] = func(c *script.Call) any {
		a, err := crypto.NewAsymmetric(c.Str(0))
		c.Check(err)
		return asymmetric{a}
	}
	m["createSign"] = func(c *script.Call) any {
		s, err := crypto.NewSigner(c.Str(0))
		c.Check(err)
		return signer{s}
	}

	// The old functions. Most take (data, key, transformation, iv); those with
	// mode and padding take (data, key, mode, padding, iv), and "Args" in the
	// name may mean that the key is base64.
	type run func(c *script.Call, s symmetric) any
	toBytes := func(c *script.Call, s symmetric) any { return s.decrypt(c, c.Str(0)) }
	toStr := func(c *script.Call, s symmetric) any { return text.UTF8.Decode(s.decrypt(c, c.Str(0))) }
	encode := func(c *script.Call, s symmetric) any { return s.encrypt(c, c.Bytes(0)) }
	encode64 := func(c *script.Call, s symmetric) any { return base64Of(s.encrypt(c, c.Bytes(0))) }
	for name, f := range map[string]run{
		"aesDecodeToByteArray": toBytes, "aesDecodeToString": toStr,
		"aesBase64DecodeToByteArray": toBytes, "aesBase64DecodeToString": toStr,
		"aesEncodeToByteArray": encode,
		"aesEncodeToString":    toStr, // it decrypts on Android too
		"aesEncodeToBase64ByteArray": func(c *script.Call, s symmetric) any {
			return []byte(base64Of(s.encrypt(c, c.Bytes(0))))
		},
		"aesEncodeToBase64String": encode64,
		"desDecodeToString":       toStr, "desBase64DecodeToString": toStr,
		"desEncodeToString":       func(c *script.Call, s symmetric) any { return text.UTF8.Decode(s.encrypt(c, c.Bytes(0))) },
		"desEncodeToBase64String": encode64,
	} {
		m[name] = func(c *script.Call) any { return f(c, newSymmetric(c, c.Str(2), c.Bytes(1), c.Bytes(3))) }
	}
	plain := func(c *script.Call, i int) []byte { return c.Bytes(i) }
	b64 := func(c *script.Call, i int) []byte {
		b, err := text.Base64Decode(c.Str(i))
		c.Check(err)
		return b
	}
	for name, d := range map[string]struct {
		cipher  string
		key, iv func(*script.Call, int) []byte
		f       run
	}{
		"aesDecodeArgsBase64Str":       {"AES", b64, b64, toStr},
		"aesEncodeArgsBase64Str":       {"AES", plain, plain, encode64},
		"tripleDESDecodeStr":           {"DESede", plain, plain, toStr},
		"tripleDESDecodeArgsBase64Str": {"DESede", b64, plain, toStr},
		"tripleDESEncodeBase64Str":     {"DESede", plain, plain, encode64},
		"tripleDESEncodeArgsBase64Str": {"DESede", b64, plain, encode64},
	} {
		m[name] = func(c *script.Call) any {
			return d.f(c, newSymmetric(c, d.cipher+"/"+c.Str(2)+"/"+c.Str(3), d.key(c, 1), d.iv(c, 4)))
		}
	}
}
