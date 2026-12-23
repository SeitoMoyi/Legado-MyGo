//go:build !android

package fonts

import "errors"

func registerPath(string, int, string) error { return errors.ErrUnsupported }
