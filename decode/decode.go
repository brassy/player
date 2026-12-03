// Package decode turns the audio streams a Slimproto server sends into
// interleaved, left-justified 32-bit PCM. FLAC, PCM, MP3 and Ogg Vorbis are
// decoded in pure Go, AAC and ALAC with macOS AudioToolbox.
package decode

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// Decoder produces PCM from an encoded stream.
type Decoder interface {
	// Rate, Channels and Bits describe the decoded audio. Bits is the source's
	// sample size; the samples themselves are always 32-bit, left-justified.
	Rate() int
	Channels() int
	Bits() int
	// Next returns the next block of interleaved samples. The slice is valid until
	// the following call. It returns io.EOF at the end of the stream.
	Next() ([]int32, error)
}

// PCMParams are the strm PCM fields. Zero values mean "read them from the
// stream": the server sends '?' for self-describing formats.
type PCMParams struct {
	Bits      int
	Rate      int
	Channels  int
	BigEndian bool
	Endian    bool // BigEndian is set explicitly
}

// ErrUnsupported is returned for formats this player does not decode.
var ErrUnsupported = errors.New("decode: unsupported format")

// Codecs is the codec list announced in HELO, matching New.
var Codecs = []string{"flc", "pcm", "aif", "mp3", "ogg", "aac", "alc"}

// New starts a decoder for the strm format code ('f', 'p', 'm', 'o', 'a',
// 'l'). An 'a' stream may be ADTS or MP4; 'l' is ALAC in MP4.
func New(format byte, p PCMParams, r io.Reader) (Decoder, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	switch format {
	case 'f':
		return newFLAC(br)
	case 'p':
		return newPCM(br, p)
	case 'm':
		return newMP3(br)
	case 'o':
		return newVorbis(br)
	case 'a', 'l':
		return newAudioToolbox(format, br)
	}
	return nil, fmt.Errorf("%w: %q", ErrUnsupported, format)
}
