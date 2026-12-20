//go:build !android

package volumekeys

// Supported reports whether this platform supports hardware volume-key page turning.
func Supported() bool { return false }

// SetHandler registers the callback invoked on volume key presses.
func SetHandler(func(dir int)) {}

// SetActive enables or disables hardware volume-key interception.
func SetActive(bool) {}
