package fonts

import (
	"os"
	"testing"
)

func TestExtractFaceInvalidData(t *testing.T) {
	if got := ExtractFace(nil, "Noto Serif CJK SC"); got != nil {
		t.Fatalf("expected nil for empty input, got %d bytes", len(got))
	}
	if got := ExtractFace([]byte("not a ttc file"), "Noto Serif CJK SC"); got != nil {
		t.Fatalf("expected nil for invalid header, got %d bytes", len(got))
	}
}

func TestExtractFaceSystemTTCIfPresent(t *testing.T) {
	for _, p := range candidateTTCPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		face := ExtractFace(b, "Noto Serif CJK SC")
		if len(face) < 1024 {
			t.Fatalf("expected extracted face from %s, got %d bytes", p, len(face))
		}
		return
	}
	t.Skip("no system NotoSerifCJK-Regular.ttc found on this host")
}
