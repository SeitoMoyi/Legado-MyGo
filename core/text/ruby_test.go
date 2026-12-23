package text

import (
	"reflect"
	"testing"
)

func TestSplitRuby(t *testing.T) {
	in := "𪚥" + MarkRuby("凪", "なぎ") + "都と\n" + MarkRuby("依依", "いい") + MarkRuby("恋", "") + "。\uFFF9壊れた"
	got, marks := SplitRuby(in)
	if want := "𪚥凪都と\n依依恋。\uFFF9壊れた"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if want := []Ruby{{1, 2, "なぎ"}, {5, 7, "いい"}}; !reflect.DeepEqual(marks, want) {
		t.Fatalf("marks = %+v, want %+v", marks, want)
	}
	if got, marks := SplitRuby("普通"); got != "普通" || marks != nil {
		t.Fatalf("plain text = %q %+v", got, marks)
	}
}
