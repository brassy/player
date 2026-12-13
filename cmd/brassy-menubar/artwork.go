package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // cover formats servers send
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// Artwork sizes: the menu shows covers at artSize points, fetched at twice that
// for Retina screens.
const (
	artSize   = 280
	artPixels = 2 * artSize
	artKeep   = 64 // covers kept in the cache
)

// artCache fetches covers into the user's cache folder, rounded and as PNG, so
// the menu can show them by path.
type artCache struct {
	dir      string
	http     *http.Client
	onChange func()

	mu      sync.Mutex
	pending map[string]bool
	failed  map[string]time.Time
}

func newArtCache(onChange func()) *artCache {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	a := &artCache{
		dir:      filepath.Join(base, "brassy-menubar", "artwork"),
		http:     &http.Client{Timeout: 10 * time.Second},
		onChange: onChange,
		pending:  map[string]bool{},
		failed:   map[string]time.Time{},
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		log.Error().Str("component", "artwork").Err(err).Msg("cache dir")
	}
	go a.prune()
	return a
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Cover returns the path of the cover for key, fetching it from src in the
// background the first time. It returns "" until the cover is ready.
func (a *artCache) Cover(key, src string) string {
	if key == "" || src == "" {
		return ""
	}
	path := filepath.Join(a.dir, "cover-"+unsafeKey.ReplaceAllString(key, "_")+".png")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending[key] || time.Since(a.failed[key]) < time.Minute {
		return ""
	}
	a.pending[key] = true
	go func() {
		err := a.fetch(src, path)
		a.mu.Lock()
		delete(a.pending, key)
		if err != nil {
			a.failed[key] = time.Now()
			log.Warn().Str("component", "artwork").Str("src", src).Err(err).Msg("fetch failed")
		}
		a.mu.Unlock()
		if err == nil && a.onChange != nil {
			a.onChange()
		}
	}()
	return ""
}

func (a *artCache) fetch(src, path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	img, _, err := image.Decode(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return err
	}
	return writePNG(path, rounded(fit(img, artPixels), artPixels/28))
}

// Placeholder returns the path of the picture shown when a track has no cover:
// a record, drawn once.
func (a *artCache) Placeholder() string {
	path := filepath.Join(a.dir, "placeholder-v2.png")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	_ = os.Remove(filepath.Join(a.dir, "placeholder-v1.png")) // the colourful one
	if err := writePNG(path, rounded(vinyl(artPixels), artPixels/28)); err != nil {
		log.Error().Str("component", "artwork").Err(err).Msg("placeholder")
		return ""
	}
	return path
}

// prune keeps the most recently used covers.
func (a *artCache) prune() {
	paths, _ := filepath.Glob(filepath.Join(a.dir, "cover-*.png"))
	if len(paths) <= artKeep {
		return
	}
	mod := map[string]time.Time{}
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			mod[p] = fi.ModTime()
		}
	}
	sort.Slice(paths, func(i, j int) bool { return mod[paths[i]].After(mod[paths[j]]) })
	for _, p := range paths[artKeep:] {
		_ = os.Remove(p)
	}
}

// coverURL is where the server serves the current track's cover, at the size
// the menu wants.
func coverURL(base, coverID, artworkURL string) string {
	if coverID != "" {
		return fmt.Sprintf("%s/music/%s/cover_%dx%d.jpg", base, url.PathEscape(coverID), artPixels, artPixels)
	}
	if artworkURL == "" {
		return ""
	}
	u, err := url.Parse(artworkURL)
	if err != nil {
		return ""
	}
	b, err := url.Parse(base + "/")
	if err != nil {
		return ""
	}
	return b.ResolveReference(u).String()
}

func writePNG(path string, img image.Image) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// fit scales img down to fit a size×size square, keeping its aspect ratio,
// with an area average so the result stays smooth.
func fit(img image.Image, size int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= size && h <= size {
		return img
	}
	scale := float64(size) / float64(max(w, h))
	nw, nh := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		y0, y1 := b.Min.Y+y*h/nh, b.Min.Y+max((y+1)*h/nh, y*h/nh+1)
		for x := range nw {
			x0, x1 := b.Min.X+x*w/nw, b.Min.X+max((x+1)*w/nw, x*w/nw+1)
			var r, g, bl, al, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					r, g, bl, al, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), al+uint64(ca), n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), uint8(al / n >> 8)})
		}
	}
	return out
}

// rounded clips img to a rectangle with corners of radius r, anti-aliased.
func rounded(img image.Image, r int) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	mask := image.NewAlpha(out.Bounds())
	w, h := b.Dx(), b.Dy()
	for y := range h {
		for x := range w {
			mask.SetAlpha(x, y, color.Alpha{uint8(255 * cornerCoverage(x, y, w, h, r))})
		}
	}
	draw.DrawMask(out, out.Bounds(), img, b.Min, mask, image.Point{}, draw.Over)
	return out
}

// cornerCoverage is how much of pixel (x, y) lies inside the rounded rectangle.
func cornerCoverage(x, y, w, h, r int) float64 {
	cx, cy := -1.0, -1.0
	switch {
	case x < r:
		cx = float64(r)
	case x >= w-r:
		cx = float64(w - r)
	}
	switch {
	case y < r:
		cy = float64(r)
	case y >= h-r:
		cy = float64(h - r)
	}
	if cx < 0 || cy < 0 {
		return 1
	}
	d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
	return math.Max(0, math.Min(1, float64(r)-d+0.5))
}

// vinyl draws a record on a graphite gradient: the placeholder cover. It is
// kept neutral so it sits quietly in a light or dark menu.
func vinyl(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	top, bottom := color.RGBA{0x48, 0x48, 0x4a, 0xff}, color.RGBA{0x2c, 0x2c, 0x2e, 0xff}
	label := color.RGBA{0x8e, 0x8e, 0x93, 0xff}
	c := float64(size) / 2
	disc := c * 0.82
	for y := range size {
		for x := range size {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			// Background: a diagonal gradient.
			t := (fx + fy) / float64(2*size)
			bg := mix(top, bottom, t)
			d := math.Hypot(fx-c, fy-c)
			var px color.RGBA
			switch {
			case d > disc:
				px = bg
			case d < c*0.06:
				px = bg // the spindle hole
			case d < c*0.28:
				px = label
			default:
				// Grooves, with a sheen across the disc.
				g := 0x14 + uint8(6*math.Abs(math.Sin(d*0.9)))
				sheen := math.Max(0, math.Cos(math.Atan2(fy-c, fx-c)*2-0.8))
				g += uint8(28 * sheen * sheen)
				px = color.RGBA{g, g, g + 2, 0xff}
			}
			// Soften the disc's edge.
			if e := disc - d; e > -1 && e < 1 {
				px = mix(bg, px, (e+1)/2)
			}
			img.SetRGBA(x, y, px)
		}
	}
	return img
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	t = math.Max(0, math.Min(1, t))
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return color.RGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 0xff}
}
