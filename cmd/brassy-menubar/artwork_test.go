package main

import (
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCoverURL(t *testing.T) {
	base := "http://192.168.1.10:8080"
	tests := []struct{ id, art, want string }{
		{"42", "/music/42/cover.jpg", base + "/music/42/cover_560x560.jpg"},
		{"", "/music/7/cover.jpg", base + "/music/7/cover.jpg"},
		{"", "http://example.com/a.jpg", "http://example.com/a.jpg"},
		{"", "", ""},
	}
	for _, tt := range tests {
		if got := coverURL(base, tt.id, tt.art); got != tt.want {
			t.Errorf("coverURL(%q, %q) = %q, want %q", tt.id, tt.art, got, tt.want)
		}
	}
}

func TestRoundedCorners(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for i := range src.Pix {
		src.Pix[i] = 0xff
	}
	img := rounded(src, 10).(*image.RGBA)
	if a := img.RGBAAt(0, 0).A; a != 0 {
		t.Errorf("corner alpha %d, want 0", a)
	}
	if a := img.RGBAAt(50, 50).A; a != 0xff {
		t.Errorf("centre alpha %d, want 255", a)
	}
	if a := img.RGBAAt(0, 50).A; a != 0xff {
		t.Errorf("edge alpha %d, want 255", a)
	}
}

// The cache fetches a cover once, scales and rounds it, and serves it by path.
func TestArtCache(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		img := image.NewRGBA(image.Rect(0, 0, 1200, 1200))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+3] = 0xc0, 0xff
		}
		_ = png.Encode(w, img)
	}))
	defer srv.Close()

	changed := make(chan struct{}, 1)
	a := &artCache{
		dir: t.TempDir(), http: srv.Client(), pending: map[string]bool{}, failed: map[string]time.Time{},
		onChange: func() { changed <- struct{}{} },
	}
	if p := a.Cover("k", srv.URL); p != "" {
		t.Fatalf("cover ready before fetching: %s", p)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no change after fetching")
	}
	p := a.Cover("k", srv.URL)
	if p == "" || hits != 1 {
		t.Fatalf("path %q after %d fetches", p, hits)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != artPixels || b.Dy() != artPixels {
		t.Fatalf("cover is %v, want %d px square", b, artPixels)
	}
	if c := color.RGBAModel.Convert(img.At(artPixels/2, artPixels/2)).(color.RGBA); c.R != 0xc0 {
		t.Fatalf("centre %v", c)
	}
	if ph := a.Placeholder(); filepath.Dir(ph) != a.dir {
		t.Fatalf("placeholder at %q", ph)
	}
}
