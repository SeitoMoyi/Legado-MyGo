package script

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSecurityEndlessLoopsTryCatchAndReDoS(t *testing.T) {
	rt := New(context.Background())
	rt.SetBudget(200 * time.Millisecond)

	// Endless loop wrapped inside try/catch must still be interrupted.
	start := time.Now()
	if _, err := rt.Eval("try { while(true){} } catch(e) { while(true){} }", nil); !errors.Is(err, ErrBudget) {
		t.Errorf("try/catch endless loop: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("try/catch loop took too long: %v", d)
	}

	// Catastrophic regex backtracking (ReDoS) must stop via regexp2.DefaultMatchTimeout (1s).
	rt2 := New(context.Background())
	rt2.SetBudget(5 * time.Second)
	t0 := time.Now()
	_, err := rt2.Eval(`/(a+)+$/.test('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!')`, nil)
	if err == nil {
		t.Fatal("expected ReDoS timeout error")
	}
	if d := time.Since(t0); d > 3*time.Second {
		t.Errorf("ReDoS took too long: %v", d)
	}
}

func TestRhinoRewritesEdgeCases(t *testing.T) {
	rt := New(context.Background())
	cases := []struct {
		name, js, want string
	}{
		{"for each over ArrayList", `var l = new java.util.ArrayList(['a','b','c']); var r = ''; for each (var x in l) r += x; r`, "abc"},
		{"for each over object values", `var r = 0; for each (var v in {a:1, b:2, c:3}) r += v; r`, "6"},
		{"multi conditional catch", `
			function check(x) {
				try { throw x; }
				catch (e if e === 1) { return 'one'; }
				catch (e if e === 2) { return 'two'; }
				catch (e) { return 'other:' + e; }
			}
			[check(1), check(2), check(9)].join(',')`, "one,two,other:9"},
		{"unmatched conditional catch rethrows", `
			try {
				try { throw 99; } catch (e if e === 1) { 'nope'; }
			} catch (outer) { 'caught:' + outer; }`, "caught:99"},
		{"nested expression closure", `var add = function(a) function(b) a + b; add(3)(4)`, "7"},
		{"JavaImporter with", `with (new JavaImporter(java.lang)) { new StringBuilder('hi').append('!').toString() }`, "hi!"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := rt.Eval(tc.js, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := Text(v); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestJavaStandIns(t *testing.T) {
	rt := New(context.Background())
	cases := []struct {
		name, js, want string
	}{
		{"URLEncoder/URLDecoder", `java.net.URLDecoder.decode(java.net.URLEncoder.encode('中 文+a', 'UTF-8'), 'UTF-8')`, "中 文+a"},
		{"java.util.Base64", `new java.lang.String(java.util.Base64.getDecoder().decode(java.util.Base64.getEncoder().encodeToString(new java.lang.String('legado').getBytes('UTF-8'))), 'UTF-8')`, "legado"},
		{"android.util.Base64", `android.util.Base64.encodeToString(new java.lang.String('hi').getBytes('UTF-8'), android.util.Base64.NO_WRAP)`, "aGk="},
		{"HashMap and ArrayList", `
			var m = new java.util.HashMap(); m.put('k', 'v');
			var l = new java.util.ArrayList(); l.add(m.get('k')); l.add('x');
			l.size() + ':' + l.get(0) + ':' + m.containsKey('k')`, "2:v:true"},
		{"MessageDigest", `
			var md = java.security.MessageDigest.getInstance('MD5');
			var b = md.digest(new java.lang.String('test').getBytes('UTF-8'));
			b.length`, "16"},
		{"Cipher AES/CBC/PKCS5Padding", `
			var key = new javax.crypto.spec.SecretKeySpec(new java.lang.String('1234567890123456').getBytes('UTF-8'), 'AES');
			var iv = new javax.crypto.spec.IvParameterSpec(new java.lang.String('abcdefghijklmnop').getBytes('UTF-8'));
			var c = javax.crypto.Cipher.getInstance('AES/CBC/PKCS5Padding');
			c.init(javax.crypto.Cipher.ENCRYPT_MODE, key, iv);
			var enc = c.doFinal(new java.lang.String('legado测试').getBytes('UTF-8'));
			java.util.Base64.getEncoder().encodeToString(enc)`, "W6GjBq+LEYMtPw8eJqm22g=="},
		{"SimpleDateFormat and Date", `
			var sdf = new java.text.SimpleDateFormat('yyyy-MM-dd HH:mm');
			sdf.setTimeZone(java.util.TimeZone.getTimeZone('GMT+8'));
			sdf.format(new java.util.Date(0))`, "1970-01-01 08:00"},
		{"System.currentTimeMillis", `java.lang.System.currentTimeMillis() > 1700000000000`, "true"},
		{"GZIP round-trip", `
			var baos = new java.io.ByteArrayOutputStream();
			var gz = new java.util.zip.GZIPOutputStream(baos);
			gz.write(new java.lang.String('压缩文本').getBytes('UTF-8'));
			gz.close();
			var gzin = new java.util.zip.GZIPInputStream(new java.io.ByteArrayInputStream(baos.toByteArray()));
			new java.lang.String(gzin.readAllBytes(), 'UTF-8')`, "压缩文本"},
		{"Jsoup.parse and DOM", `
			var doc = org.jsoup.Jsoup.parse('<div><a href="/x">链接</a></div>', 'https://a.test');
			doc.selectFirst('a').absUrl('href') + '|' + doc.select('a').text()`, "https://a.test/x|链接"},
		{"String.format", `java.lang.String.format('%s:%03d', 'ch', 7)`, "ch:007"},
		{"String.split limit CJK", `new java.lang.String('甲,乙,丙,丁').split(',', 2).join('|')`, "甲|乙,丙,丁"},
		{"Pattern.matcher UTF-16 offsets", `var m = java.util.regex.Pattern.compile('测试').matcher('前缀测试后缀'); m.find() + ':' + m.start() + ':' + m.end()`, "true:2:4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := rt.Eval(tc.js, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := Text(v); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	// Swallowed unknown Java class inside try/catch MUST still be written to Log.
	var logs []string
	rt.Log = func(s string) { logs = append(logs, s) }
	v, err := rt.Eval(`try { new com.example.MissingThing(); } catch(e) { 'swallowed'; }`, nil)
	if err != nil || Text(v) != "swallowed" {
		t.Fatalf("got %v, %v", v, err)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "com.example.MissingThing") {
		t.Errorf("swallowed unknown class was not logged: %v", logs)
	}
}
