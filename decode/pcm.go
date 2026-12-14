package decode

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// pcmDecoder reads uncompressed PCM: a WAV or AIFF file, or raw samples
// described by the strm parameters.
type pcmDecoder struct {
	r         io.Reader
	rate, ch  int
	bits      int
	bigEndian bool
	unsigned8 bool // WAV stores 8-bit samples unsigned
	float     bool
	raw       []byte
	buf       []int32
}

func newPCM(br *bufio.Reader, p PCMParams) (Decoder, error) {
	magic, err := br.Peek(12)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("pcm: %w", err)
	}
	var d *pcmDecoder
	switch {
	case len(magic) == 12 && string(magic[:4]) == "RIFF" && string(magic[8:12]) == "WAVE":
		d, err = parseWAV(br)
	case len(magic) == 12 && string(magic[:4]) == "FORM" && (string(magic[8:12]) == "AIFF" || string(magic[8:12]) == "AIFC"):
		d, err = parseAIFF(br)
	default:
		// Raw samples; what the server leaves out defaults to CD audio in
		// network order (audio/L16).
		d = &pcmDecoder{r: br, rate: 44100, ch: 2, bits: 16, bigEndian: true}
		if p.Rate > 0 {
			d.rate = p.Rate
		}
		if p.Channels > 0 {
			d.ch = p.Channels
		}
		if p.Bits > 0 {
			d.bits = p.Bits
		}
		if p.Endian {
			d.bigEndian = p.BigEndian
		}
	}
	if err != nil {
		return nil, err
	}
	if d.rate <= 0 || d.ch <= 0 || d.ch > 8 {
		return nil, fmt.Errorf("pcm: bad format: %d Hz, %d channels", d.rate, d.ch)
	}
	switch d.bits {
	case 8, 16, 24, 32:
	default:
		return nil, fmt.Errorf("%w: %d-bit PCM", ErrUnsupported, d.bits)
	}
	if d.float && d.bits != 32 {
		return nil, fmt.Errorf("%w: %d-bit float PCM", ErrUnsupported, d.bits)
	}
	frame := d.ch * d.bits / 8
	d.raw = make([]byte, frame*4096)
	return d, nil
}

func (d *pcmDecoder) Rate() int     { return d.rate }
func (d *pcmDecoder) Channels() int { return d.ch }
func (d *pcmDecoder) Bits() int     { return d.bits }

//nolint:gocognit // one loop per sample width, inline on the hot path
func (d *pcmDecoder) Next() ([]int32, error) {
	n, err := io.ReadFull(d.r, d.raw)
	frame := d.ch * d.bits / 8
	n -= n % frame
	if n == 0 {
		if err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
			err = io.EOF
		}
		return nil, err
	}
	d.buf = d.buf[:0]
	b := d.raw[:n]
	switch d.bits {
	case 8:
		for _, v := range b {
			s := int32(int8(v))
			if d.unsigned8 {
				s = int32(v) - 128
			}
			d.buf = append(d.buf, s<<24)
		}
	case 16:
		for i := 0; i < n; i += 2 {
			var v uint16
			if d.bigEndian {
				v = binary.BigEndian.Uint16(b[i:])
			} else {
				v = binary.LittleEndian.Uint16(b[i:])
			}
			d.buf = append(d.buf, int32(int16(v))<<16)
		}
	case 24:
		for i := 0; i < n; i += 3 {
			var v uint32
			if d.bigEndian {
				v = uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8
			} else {
				v = uint32(b[i+2])<<24 | uint32(b[i+1])<<16 | uint32(b[i])<<8
			}
			d.buf = append(d.buf, int32(v))
		}
	case 32:
		for i := 0; i < n; i += 4 {
			var v uint32
			if d.bigEndian {
				v = binary.BigEndian.Uint32(b[i:])
			} else {
				v = binary.LittleEndian.Uint32(b[i:])
			}
			if d.float {
				f := math.Round(float64(math.Float32frombits(v)) * (1 << 31))
				d.buf = append(d.buf, int32(max(math.MinInt32, min(f, math.MaxInt32))))
			} else {
				d.buf = append(d.buf, int32(v))
			}
		}
	}
	return d.buf, nil
}

// parseWAV reads the RIFF chunks up to the data chunk.
func parseWAV(r io.Reader) (*pcmDecoder, error) {
	if _, err := io.CopyN(io.Discard, r, 12); err != nil {
		return nil, fmt.Errorf("wav: %w", err)
	}
	d := &pcmDecoder{r: r}
	haveFmt := false
	for {
		id, size, err := chunkHeader(r, binary.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("wav: %w", err)
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, errors.New("wav: short fmt chunk")
			}
			b := make([]byte, size+size&1)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, fmt.Errorf("wav: %w", err)
			}
			tag := binary.LittleEndian.Uint16(b[0:])
			d.ch = int(binary.LittleEndian.Uint16(b[2:]))
			d.rate = int(binary.LittleEndian.Uint32(b[4:]))
			d.bits = int(binary.LittleEndian.Uint16(b[14:]))
			if tag == 0xfffe && size >= 26 { // WAVE_FORMAT_EXTENSIBLE: the subformat GUID starts with the tag
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			switch tag {
			case 1:
			case 3:
				d.float = true
			default:
				return nil, fmt.Errorf("%w: WAV format tag %#x", ErrUnsupported, tag)
			}
			d.unsigned8 = d.bits == 8
			haveFmt = true
		case "data":
			if !haveFmt {
				return nil, errors.New("wav: data before fmt")
			}
			// Streamed WAVs often carry a size of 0 or 0xffffffff; read to the end.
			return d, nil
		default:
			if _, err := io.CopyN(io.Discard, r, int64(size)+int64(size&1)); err != nil {
				return nil, fmt.Errorf("wav: %w", err)
			}
		}
	}
}

// parseAIFF reads the IFF chunks up to the sound data.
//
//nolint:gocognit // a format walk with one branch per chunk type; split up it reads worse
func parseAIFF(r io.Reader) (*pcmDecoder, error) {
	head := make([]byte, 12)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, fmt.Errorf("aiff: %w", err)
	}
	aifc := string(head[8:12]) == "AIFC"
	d := &pcmDecoder{r: r, bigEndian: true}
	haveComm := false
	for {
		id, size, err := chunkHeader(r, binary.BigEndian)
		if err != nil {
			return nil, fmt.Errorf("aiff: %w", err)
		}
		switch id {
		case "COMM":
			if size < 18 {
				return nil, errors.New("aiff: short COMM chunk")
			}
			b := make([]byte, size+size&1)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, fmt.Errorf("aiff: %w", err)
			}
			d.ch = int(binary.BigEndian.Uint16(b[0:]))
			d.bits = int(binary.BigEndian.Uint16(b[6:]))
			d.rate = int(extended80(b[8:18]))
			if aifc && size >= 22 {
				switch comp := string(b[18:22]); comp {
				case "NONE", "twos":
				case "sowt":
					d.bigEndian = false
				case "fl32", "FL32":
					d.float = true
				default:
					return nil, fmt.Errorf("%w: AIFF-C compression %q", ErrUnsupported, comp)
				}
			}
			// AIFF sample sizes that are not whole bytes are stored padded.
			d.bits = (d.bits + 7) / 8 * 8
			haveComm = true
		case "SSND":
			if !haveComm {
				return nil, errors.New("aiff: SSND before COMM")
			}
			b := make([]byte, 8)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, fmt.Errorf("aiff: %w", err)
			}
			if off := binary.BigEndian.Uint32(b); off > 0 {
				if _, err := io.CopyN(io.Discard, r, int64(off)); err != nil {
					return nil, fmt.Errorf("aiff: %w", err)
				}
			}
			return d, nil
		default:
			if _, err := io.CopyN(io.Discard, r, int64(size)+int64(size&1)); err != nil {
				return nil, fmt.Errorf("aiff: %w", err)
			}
		}
	}
}

func chunkHeader(r io.Reader, order binary.ByteOrder) (string, uint32, error) {
	var h [8]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return "", 0, err
	}
	return string(h[:4]), order.Uint32(h[4:]), nil
}

// extended80 decodes the 80-bit IEEE extended float AIFF uses for the rate.
func extended80(b []byte) float64 {
	exp := int(binary.BigEndian.Uint16(b[0:]) & 0x7fff)
	mant := binary.BigEndian.Uint64(b[2:])
	if exp == 0 && mant == 0 {
		return 0
	}
	v := math.Ldexp(float64(mant), exp-16383-63)
	if b[0]&0x80 != 0 {
		v = -v
	}
	return v
}
