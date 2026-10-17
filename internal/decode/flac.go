package decode

import (
	"bufio"
	"fmt"
	"io"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
)

// flacDecoder decodes FLAC. A stream normally starts with the "fLaC" header,
// but a seek is served as a byte range that starts at a frame, with no header;
// then the format comes from the frame headers.
type flacDecoder struct {
	stream *flac.Stream // nil for a headerless stream
	r      io.Reader
	first  *frame.Frame // already parsed, to return first
	rate   int
	ch     int
	bits   int
	buf    []int32
}

func newFLAC(br *bufio.Reader) (Decoder, error) {
	d := &flacDecoder{r: br}
	magic, err := br.Peek(4)
	if err != nil {
		return nil, fmt.Errorf("flac: %w", err)
	}
	if string(magic) == "fLaC" || string(magic[:3]) == "ID3" {
		s, err := flac.New(br)
		if err != nil {
			return nil, fmt.Errorf("flac: %w", err)
		}
		d.stream = s
		d.rate, d.ch, d.bits = int(s.Info.SampleRate), int(s.Info.NChannels), int(s.Info.BitsPerSample)
		return d, nil
	}
	f, err := frame.Parse(br)
	if err != nil {
		return nil, fmt.Errorf("flac: headerless stream: %w", err)
	}
	d.first = f
	d.rate, d.ch, d.bits = int(f.SampleRate), f.Channels.Count(), int(f.BitsPerSample)
	return d, nil
}

func (d *flacDecoder) Rate() int     { return d.rate }
func (d *flacDecoder) Channels() int { return d.ch }
func (d *flacDecoder) Bits() int     { return d.bits }

func (d *flacDecoder) Next() ([]int32, error) {
	var f *frame.Frame
	var err error
	switch {
	case d.first != nil:
		f, d.first = d.first, nil
	case d.stream != nil:
		f, err = d.stream.ParseNext()
	default:
		f, err = frame.Parse(d.r)
	}
	if err != nil {
		return nil, err
	}
	if len(f.Subframes) != d.ch {
		return nil, fmt.Errorf("flac: frame with %d channels in a %d-channel stream", len(f.Subframes), d.ch)
	}
	bits := int(f.BitsPerSample)
	if bits == 0 {
		bits = d.bits
	}
	shift := uint(32 - bits)
	n := len(f.Subframes[0].Samples)
	d.buf = d.buf[:0]
	for i := range n {
		for c := range d.ch {
			d.buf = append(d.buf, f.Subframes[c].Samples[i]<<shift)
		}
	}
	return d.buf, nil
}
