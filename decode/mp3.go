package decode

import (
	"bufio"
	"encoding/binary"
	"fmt"

	"github.com/hajimehoshi/go-mp3"
)

// mp3Decoder decodes MP3 to 16-bit stereo, which is what go-mp3 produces.
type mp3Decoder struct {
	d   *mp3.Decoder
	raw []byte
	buf []int32
}

func newMP3(br *bufio.Reader) (Decoder, error) {
	d, err := mp3.NewDecoder(br)
	if err != nil {
		return nil, fmt.Errorf("mp3: %w", err)
	}
	return &mp3Decoder{d: d, raw: make([]byte, 16<<10)}, nil
}

func (d *mp3Decoder) Rate() int     { return d.d.SampleRate() }
func (d *mp3Decoder) Channels() int { return 2 }
func (d *mp3Decoder) Bits() int     { return 16 }

func (d *mp3Decoder) Next() ([]int32, error) {
	n, err := d.d.Read(d.raw)
	n &^= 1
	d.buf = d.buf[:0]
	for i := 0; i < n; i += 2 {
		d.buf = append(d.buf, int32(int16(binary.LittleEndian.Uint16(d.raw[i:])))<<16)
	}
	if len(d.buf) > 0 {
		return d.buf, nil
	}
	return nil, err
}
