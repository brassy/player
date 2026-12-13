package macui

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"testing"
)

func TestProgress(t *testing.T) {
	for i, c := range []struct {
		target float64
		drag   bool
	}{{-1, false}, {0.3, false}, {0.3, true}, {0.95, true}} {
		for _, dark := range []bool{false, true} {
			b, err := Progress(280, 0.8, c.target, c.drag, "2:58", "−0:40", dark)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if r := img.Bounds(); r.Dx() != 560 || r.Dy() != 56 {
				t.Fatalf("bounds %v, want 560×56", r)
			}
			if p := os.Getenv("MACUI_PREVIEW"); p != "" {
				mode := "light"
				if dark {
					mode = "dark"
				}
				_ = os.WriteFile(fmt.Sprintf("%s/progress-%d-%s.png", p, i, mode), b, 0o644)
			}
		}
	}
}

func TestSymbol(t *testing.T) {
	if !Symbol("BrassyMenubarTestPlay", "play.fill", 13, false) {
		t.Fatal("play.fill not found")
	}
	if Symbol("BrassyMenubarTestNone", "no.such.symbol.here", 13, false) {
		t.Fatal("unknown symbol registered")
	}
}
