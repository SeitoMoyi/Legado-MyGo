package ui

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// MyGo caches registered font files under os.UserCacheDir. Keep that cache
	// alive for the whole test process so later Testers can still read fonts
	// registered by an earlier test.
	cache, err := os.MkdirTemp("", "legado-mygo-test-cache-")
	if err == nil {
		_ = os.Setenv("XDG_CACHE_HOME", cache)
	}
	code := m.Run()
	if err == nil {
		_ = os.RemoveAll(cache)
	}
	os.Exit(code)
}
