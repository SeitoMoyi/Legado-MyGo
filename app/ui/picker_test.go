package ui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/egoist/mygo"
)

func TestIsPickerCancel(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"mygo canceled", mygo.ErrCanceled, true},
		{"wrapped mygo canceled", fmt.Errorf("open: %w", mygo.ErrCanceled), true},
		{"context canceled", context.Canceled, true},
		{"wrapped context canceled", fmt.Errorf("open: %w", context.Canceled), true},
		{"text fallback canceled", errors.New("mygo: canceled"), true},
		{"text fallback Cancelled", errors.New("User Cancelled"), true},
		{"other error", errors.New("permission denied"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPickerCancel(tc.err); got != tc.want {
				t.Fatalf("isPickerCancel(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
