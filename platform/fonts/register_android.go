//go:build android

package fonts

import (
	"context"
	"time"

	"github.com/egoist/mygo"
)

var plugin = mygo.Native("fonts")

// registerPath registers face index of the font file at path without reading
// it into memory.
func registerPath(path string, index int, family string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return plugin.Call(ctx, "register", map[string]any{"path": path, "index": index, "family": family}, nil)
}
