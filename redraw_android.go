package main

import _ "unsafe" // for go:linkname

// noPartial makes MyGo draw every frame whole on Android, as MYGO_PARTIAL=0
// does; the app has no way to set that variable early enough. MyGo v1.0.0-beta.15
// draws only what changed where EGL says it keeps the last frame. The Adreno 730
// says so and does not: old and new content mixed on the Redmi K60. If a later
// MyGo renames the variable the build fails: test on a real phone, then drop this.
//
//go:linkname noPartial github.com/egoist/mygo/internal/gpu/gl.noPartial
var noPartial bool

func init() { noPartial = true }
