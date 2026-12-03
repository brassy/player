package decode

import (
	"bufio"
	"fmt"
	"math"

	"github.com/jfreymuth/oggvorbis"
)

// vorbisDecoder decodes Ogg Vorbis from its float output.
type vorbisDecoder struct {
	r   *oggvorbis.Reader
	f   []float32
	buf []int32
}

func newVorbis(br *bufio.Reader) (Decoder, error) {
	r, err := oggvorbis.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("ogg: %w", err)
	}
	return &vorbisDecoder{r: r, f: make([]float32, 4096*r.Channels())}, nil
}

func (d *vorbisDecoder) Rate() int     { return d.r.SampleRate() }
func (d *vorbisDecoder) Channels() int { return d.r.Channels() }
func (d *vorbisDecoder) Bits() int     { return 32 }

func (d *vorbisDecoder) Next() ([]int32, error) {
	n, err := d.r.Read(d.f)
	d.buf = d.buf[:0]
	for _, s := range d.f[:n] {
		v := math.Round(float64(s) * (1 << 31))
		d.buf = append(d.buf, int32(max(math.MinInt32, min(v, math.MaxInt32))))
	}
	if len(d.buf) > 0 {
		return d.buf, nil
	}
	return nil, err
}
