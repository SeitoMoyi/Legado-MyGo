package source

import (
	"errors"

	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

// MigrateSourceLogin moves secrets, in-memory login marks and cookies from
// oldURL to newURL after a source's address changed. Cache rows are migrated
// by the store transaction.
func (e *Engine) MigrateSourceLogin(oldURL, newURL string) error {
	if e == nil || oldURL == "" || oldURL == newURL {
		return nil
	}
	var errs []error
	if e.Host.Secrets != nil {
		for _, prefix := range []string{"userInfo_", "loginHeader_"} {
			if v, ok := e.Host.Secrets.Secret(prefix + oldURL); ok {
				if err := e.Host.Secrets.SetSecret(prefix+newURL, v); err != nil {
					errs = append(errs, err)
				} else {
					_ = e.Host.Secrets.DeleteSecret(prefix + oldURL)
				}
			}
		}
	}
	if v := e.memory.get("loginSaved_" + oldURL); v != nil {
		e.memory.put("loginSaved_"+newURL, v)
		e.memory.remove("loginSaved_" + oldURL)
	}
	if e.Net != nil && e.Net.Cookies != nil && text.SubDomain(oldURL) != text.SubDomain(newURL) {
		if ck := e.Net.Cookies.Get(oldURL); ck != "" {
			merged := net.MergeCookies(e.Net.Cookies.Get(newURL), ck)
			e.Net.Cookies.Set(newURL, merged)
		}
	}
	return errors.Join(errs...)
}
