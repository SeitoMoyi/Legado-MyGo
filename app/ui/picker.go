package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo"
)

func isPickerCancel(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mygo.ErrCanceled) || errors.Is(err, context.Canceled) {
		return true
	}
	// Dialog.Open returns (nil, nil) on cancel and has no dialog cancel type;
	// mygo.ErrCanceled is for document commands and mobile backends turn host
	// messages into plain errors, so keep the text check here only.
	return strings.Contains(strings.ToLower(err.Error()), "cancel")
}
