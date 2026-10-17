package macui

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

func TestProgress(t *testing.T) {
	for _, dark := range []bool{false, true} {
		b, err := Progress(280, 0.8, 0.3, "2:58", "−0:40", dark)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if r := img.Bounds(); r.Dx() != 560 || r.Dy() != 52 {
			t.Fatalf("bounds %v, want 560×52", r)
		}
		if p := os.Getenv("MACUI_PREVIEW"); p != "" {
			name := p + "/progress-light.png"
			if dark {
				name = p + "/progress-dark.png"
			}
			_ = os.WriteFile(name, b, 0o644)
		}
	}
}

func TestSymbol(t *testing.T) {
	if !Symbol("MusicClientTestPlay", "play.fill", 13, false) {
		t.Fatal("play.fill not found")
	}
	if Symbol("MusicClientTestNone", "no.such.symbol.here", 13, false) {
		t.Fatal("unknown symbol registered")
	}
}
