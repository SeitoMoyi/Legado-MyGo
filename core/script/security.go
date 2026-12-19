package script

import (
	"hash"

	"legado-mygo/core/crypto"
	"legado-mygo/core/text"
)

func init() {
	Register(digestClass, macClass, cipherClass, keyClass, ivClass, base64Class, base64CoderClass, androidBase64Class)
}

type digest struct {
	h    hash.Hash
	name string
}

func (*digest) JavaClass() *Class { return digestClass }

func hashOf(c *Call) hash.Hash {
	h := c.This.(*digest).h
	if h == nil {
		c.Failf("还没有设置密钥")
	}
	return h
}

// finish ends a digest, optionally with more data, and starts it again.
func finish(c *Call) any {
	h := hashOf(c)
	if c.Len() > 0 {
		h.Write(c.Bytes(0))
	}
	out := h.Sum(nil)
	h.Reset()
	return out
}

func update(c *Call) any { hashOf(c).Write(c.Bytes(0)); return nil }

var digestClass = &Class{Name: "java.security.MessageDigest", Static: map[string]Method{
	"getInstance": func(c *Call) any {
		h, err := crypto.NewHash(c.Str(0))
		if err != nil {
			c.Fail(Named("java.security.NoSuchAlgorithmException", err))
		}
		return &digest{h, c.Str(0)}
	},
}, Methods: map[string]Method{
	"update": update,
	"digest": finish,
	"reset":  func(c *Call) any { hashOf(c).Reset(); return nil },
}}

type mac struct{ digest }

func (*mac) JavaClass() *Class { return macClass }

var macClass = &Class{Name: "javax.crypto.Mac", Static: map[string]Method{
	"getInstance": func(c *Call) any { return &mac{digest{name: c.Str(0)}} },
}, Methods: map[string]Method{
	"init": func(c *Call) any {
		k, ok := c.Any(0).(*key)
		if !ok {
			c.Failf("Mac.init 的参数应为 SecretKeySpec")
		}
		m := c.This.(*mac)
		h, err := crypto.NewHMAC(m.name, k.b)
		c.Check(err)
		m.h = h
		return nil
	},
	"update":  func(c *Call) any { c.This = &c.This.(*mac).digest; return update(c) },
	"doFinal": func(c *Call) any { c.This = &c.This.(*mac).digest; return finish(c) },
}}

type key struct {
	b    []byte
	name string
}

func (*key) JavaClass() *Class { return keyClass }

var keyClass = &Class{Name: "javax.crypto.spec.SecretKeySpec",
	New: func(c *Call) any {
		if c.Len() >= 4 {
			b, from, n := c.Bytes(0), int(c.Int(1)), int(c.Int(2))
			if from < 0 || n < 0 || from+n > len(b) {
				c.Failf("密钥范围越界")
			}
			return &key{b[from : from+n], c.Str(3)}
		}
		return &key{c.Bytes(0), c.Str(1)}
	},
	Methods: map[string]Method{"getEncoded": func(c *Call) any { return c.This.(*key).b }},
}

type iv struct{ b []byte }

func (*iv) JavaClass() *Class { return ivClass }

var ivClass = &Class{Name: "javax.crypto.spec.IvParameterSpec",
	New:     func(c *Call) any { return &iv{c.Bytes(0)} },
	Methods: map[string]Method{"getIV": func(c *Call) any { return c.This.(*iv).b }},
}

type cipher struct {
	name    string
	s       *crypto.Symmetric
	encrypt bool
	pending []byte
}

func (*cipher) JavaClass() *Class { return cipherClass }

var cipherClass = &Class{Name: "javax.crypto.Cipher", Static: map[string]Method{
	"getInstance": func(c *Call) any { return &cipher{name: c.Str(0)} },
}, Const: map[string]any{"ENCRYPT_MODE": int64(1), "DECRYPT_MODE": int64(2)}, Methods: map[string]Method{
	"init": func(c *Call) any {
		x := c.This.(*cipher)
		k, ok := c.Any(1).(*key)
		if !ok {
			c.Failf("Cipher.init 的密钥应为 SecretKeySpec")
		}
		var v []byte
		if !c.Null(2) {
			i, ok := c.Any(2).(*iv)
			if !ok {
				c.Failf("Cipher.init 的第 3 个参数应为 IvParameterSpec")
			}
			v = i.b
		}
		s, err := crypto.NewSymmetric(x.name, k.b, v)
		c.Check(err)
		x.s, x.encrypt, x.pending = s, c.Int(0) == 1, nil
		return nil
	},
	"update": func(c *Call) any {
		x := c.This.(*cipher)
		x.pending = append(x.pending, c.Bytes(0)...)
		return []byte{}
	},
	"doFinal": func(c *Call) any {
		x := c.This.(*cipher)
		if x.s == nil {
			c.Failf("Cipher 还没有 init")
		}
		data := append(x.pending, c.Bytes(0)...)
		x.pending = nil
		f := x.s.Decrypt
		if x.encrypt {
			f = x.s.Encrypt
		}
		out, err := f(data)
		if err != nil {
			c.Fail(Named("javax.crypto.BadPaddingException", err))
		}
		return out
	},
}}

var base64Class = &Class{Name: "java.util.Base64", Static: map[string]Method{
	"getEncoder":     func(c *Call) any { return &base64Coder{2} },
	"getUrlEncoder":  func(c *Call) any { return &base64Coder{2 | 8} },
	"getMimeEncoder": func(c *Call) any { return &base64Coder{2} },
	"getDecoder":     func(c *Call) any { return &base64Coder{2} },
	"getUrlDecoder":  func(c *Call) any { return &base64Coder{8} },
	"getMimeDecoder": func(c *Call) any { return &base64Coder{2} },
}}

type base64Coder struct{ flags int }

func (*base64Coder) JavaClass() *Class { return base64CoderClass }

func decode64(c *Call) any {
	b, err := text.Base64Decode(string(c.Bytes(0)))
	if err != nil {
		c.Fail(Named("java.lang.IllegalArgumentException", err))
	}
	return b
}

var base64CoderClass = &Class{Name: "java.util.Base64$Encoder", Methods: map[string]Method{
	"encodeToString": func(c *Call) any { return text.Base64Encode(c.Bytes(0), c.This.(*base64Coder).flags) },
	"encode":         func(c *Call) any { return []byte(text.Base64Encode(c.Bytes(0), c.This.(*base64Coder).flags)) },
	"decode":         decode64,
	"withoutPadding": func(c *Call) any { return &base64Coder{c.This.(*base64Coder).flags | 1} },
}}

var androidBase64Class = &Class{Name: "android.util.Base64", Static: map[string]Method{
	"encodeToString": func(c *Call) any { return text.Base64Encode(c.Bytes(0), int(c.OptInt(1, 0))) },
	"encode":         func(c *Call) any { return []byte(text.Base64Encode(c.Bytes(0), int(c.OptInt(1, 0)))) },
	"decode":         decode64,
}, Const: map[string]any{"DEFAULT": int64(0), "NO_PADDING": int64(1), "NO_WRAP": int64(2), "CRLF": int64(4), "URL_SAFE": int64(8)}}
