package source

import (
	"strings"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func TestMigrateSourceLogin(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eng := New(db)

	oldURL, newURL := "https://one-host.test/book", "https://two-other.test/book"
	if err := eng.Host.Secrets.SetSecret("userInfo_"+oldURL, `{"u":"1"}`); err != nil {
		t.Fatal(err)
	}
	if err := eng.Host.Secrets.SetSecret("loginHeader_"+oldURL, `{"Authorization":"x"}`); err != nil {
		t.Fatal(err)
	}
	oldSrc := &model.BookSource{URL: oldURL, LoginUI: `[{"name":"u","type":"text"}]`}
	if err := eng.markLogin(oldSrc, true); err != nil {
		t.Fatal(err)
	}
	eng.Net.Cookies.Set(oldURL, "sid=abc")

	if err := eng.MigrateSourceLogin(oldURL, newURL); err != nil {
		t.Fatal(err)
	}
	if _, ok := eng.Host.Secrets.Secret("userInfo_" + oldURL); ok {
		t.Fatal("old secret not removed")
	}
	if v, ok := eng.Host.Secrets.Secret("userInfo_" + newURL); !ok || v != `{"u":"1"}` {
		t.Fatalf("userInfo not migrated: %q %v", v, ok)
	}
	if v, ok := eng.Host.Secrets.Secret("loginHeader_" + newURL); !ok || v != `{"Authorization":"x"}` {
		t.Fatalf("loginHeader not migrated: %q %v", v, ok)
	}
	if !eng.LoginSaved(&model.BookSource{URL: newURL, LoginUI: oldSrc.LoginUI}) {
		t.Fatal("login mark not kept")
	}
	if ck := eng.Net.Cookies.Get(newURL); !strings.Contains(ck, "sid=abc") {
		t.Fatalf("cookies not migrated: %q", ck)
	}
}
