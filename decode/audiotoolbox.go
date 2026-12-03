package decode

/*
#cgo LDFLAGS: -framework AudioToolbox
#include <AudioToolbox/AudioToolbox.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// statusMore is the input proc's status for "no packet queued yet": the
// converter returns what it has decoded along with it, and Go feeds more bytes.
#define statusMore 0x6d6f7265

typedef struct atdec {
	AudioFileStreamID stream;
	AudioConverterRef conv;
	AudioStreamBasicDescription in;
	OSStatus err;
	int eof;

	// Queued packets. Offsets in descs are relative to data.
	unsigned char *data;
	size_t len, cap;
	AudioStreamPacketDescription *descs;
	size_t n, dcap, next;

	// The packet handed to the converter, kept until the next input call.
	unsigned char *pkt;
	size_t pktcap;
	AudioStreamPacketDescription pktdesc;

	// From the packet table: frames to drop at the start, and the valid
	// frames after them (-1 when unknown).
	int64_t skip, left;
} atdec;

static void atdecProp(void *user, AudioFileStreamID stream, AudioFileStreamPropertyID id, AudioFileStreamPropertyFlags *flags) {
	atdec *d = user;
	if (id != kAudioFileStreamProperty_ReadyToProducePackets || d->conv != NULL || d->err != noErr) {
		return;
	}
	UInt32 size = sizeof(d->in);
	OSStatus err = AudioFileStreamGetProperty(stream, kAudioFileStreamProperty_DataFormat, &size, &d->in);
	if (err != noErr) {
		d->err = err;
		return;
	}

	Float64 baseRate = d->in.mSampleRate;
	UInt32 baseFrames = d->in.mFramesPerPacket;

	// HE-AAC lists its SBR layer first; pick the first format this system decodes.
	Boolean writable;
	if (AudioFileStreamGetPropertyInfo(stream, kAudioFileStreamProperty_FormatList, &size, &writable) == noErr && size > 0) {
		AudioFormatListItem *list = malloc(size);
		if (list != NULL) {
			if (AudioFileStreamGetProperty(stream, kAudioFileStreamProperty_FormatList, &size, list) == noErr) {
				UInt32 idx = 0, isize = sizeof(idx);
				if (AudioFormatGetProperty(kAudioFormatProperty_FirstPlayableFormatFromList, size, list, &isize, &idx) == noErr &&
				    idx < size / sizeof(AudioFormatListItem)) {
					d->in = list[idx].mASBD;
				}
			}
			free(list);
		}
	}

	AudioStreamBasicDescription out = {0};
	out.mSampleRate = d->in.mSampleRate;
	out.mFormatID = kAudioFormatLinearPCM;
	out.mFormatFlags = kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked;
	out.mBitsPerChannel = 32;
	out.mChannelsPerFrame = d->in.mChannelsPerFrame;
	out.mBytesPerFrame = 4 * out.mChannelsPerFrame;
	out.mFramesPerPacket = 1;
	out.mBytesPerPacket = out.mBytesPerFrame;
	err = AudioConverterNew(&d->in, &out, &d->conv);
	if (err != noErr) {
		d->conv = NULL;
		d->err = err;
		return;
	}

	if (AudioFileStreamGetPropertyInfo(stream, kAudioFileStreamProperty_MagicCookieData, &size, &writable) == noErr && size > 0) {
		void *cookie = malloc(size);
		if (cookie == NULL) {
			d->err = kAudio_MemFullError;
			return;
		}
		err = AudioFileStreamGetProperty(stream, kAudioFileStreamProperty_MagicCookieData, &size, cookie);
		if (err == noErr) {
			err = AudioConverterSetProperty(d->conv, kAudioConverterDecompressionMagicCookie, size, cookie);
		}
		free(cookie);
		if (err != noErr) {
			d->err = err;
			return;
		}
	}

	AudioFilePacketTableInfo pt;
	size = sizeof(pt);
	UInt64 packets = 0;
	UInt32 psize = sizeof(packets);
	// The table must fit this stream's packets. A seek head rebuilt from a file
	// whose gapless info is in iTunSMPB keeps the whole file's table, and
	// trimming by it would drop the priming again at the seek point.
	if (AudioFileStreamGetProperty(stream, kAudioFileStreamProperty_PacketTableInfo, &size, &pt) == noErr && pt.mNumberValidFrames > 0 &&
	    AudioFileStreamGetProperty(stream, kAudioFileStreamProperty_AudioDataPacketCount, &psize, &packets) == noErr &&
	    baseFrames > 0 && (UInt64)pt.mPrimingFrames + (UInt64)pt.mNumberValidFrames <= packets * baseFrames) {
		// The table counts frames at the base layer's rate, half the output
		// rate for HE-AAC.
		Float64 scale = baseRate > 0 ? d->in.mSampleRate / baseRate : 1;
		d->skip = (int64_t)(pt.mPrimingFrames * scale);
		d->left = (int64_t)(pt.mNumberValidFrames * scale);
	}
}

static int atdecGrow(void **p, size_t *cap, size_t need, size_t elem) {
	if (need <= *cap) {
		return 1;
	}
	size_t c = *cap ? *cap : 64;
	while (c < need) {
		c *= 2;
	}
	void *q = realloc(*p, c * elem);
	if (q == NULL) {
		return 0;
	}
	*p = q;
	*cap = c;
	return 1;
}

static void atdecPackets(void *user, UInt32 nbytes, UInt32 npackets, const void *data, AudioStreamPacketDescription *descs) {
	atdec *d = user;
	if (d->err != noErr || npackets == 0) {
		return;
	}
	if (!atdecGrow((void **)&d->data, &d->cap, d->len + nbytes, 1) ||
	    !atdecGrow((void **)&d->descs, &d->dcap, d->n + npackets, sizeof(*d->descs))) {
		d->err = kAudio_MemFullError;
		return;
	}
	memcpy(d->data + d->len, data, nbytes);
	for (UInt32 i = 0; i < npackets; i++) {
		AudioStreamPacketDescription p;
		if (descs != NULL) {
			p = descs[i];
		} else {
			// Constant bit rate: the stream sends no descriptions.
			p.mStartOffset = (SInt64)i * d->in.mBytesPerPacket;
			p.mDataByteSize = d->in.mBytesPerPacket;
			p.mVariableFramesInPacket = 0;
		}
		p.mStartOffset += d->len;
		d->descs[d->n++] = p;
	}
	d->len += nbytes;
}

static OSStatus atdecInput(AudioConverterRef conv, UInt32 *npackets, AudioBufferList *io, AudioStreamPacketDescription **desc, void *user) {
	atdec *d = user;
	if (d->next >= d->n) {
		*npackets = 0;
		io->mBuffers[0].mData = NULL;
		io->mBuffers[0].mDataByteSize = 0;
		return d->eof ? noErr : statusMore;
	}
	AudioStreamPacketDescription p = d->descs[d->next++];
	if (!atdecGrow((void **)&d->pkt, &d->pktcap, p.mDataByteSize, 1)) {
		*npackets = 0;
		return kAudio_MemFullError;
	}
	memcpy(d->pkt, d->data + p.mStartOffset, p.mDataByteSize);
	d->pktdesc = p;
	d->pktdesc.mStartOffset = 0;
	io->mNumberBuffers = 1;
	io->mBuffers[0].mData = d->pkt;
	io->mBuffers[0].mDataByteSize = p.mDataByteSize;
	io->mBuffers[0].mNumberChannels = d->in.mChannelsPerFrame;
	if (desc != NULL) {
		*desc = &d->pktdesc;
	}
	*npackets = 1;
	return noErr;
}

static atdec *atdecNew(AudioFileTypeID hint, OSStatus *err) {
	atdec *d = calloc(1, sizeof(atdec));
	if (d == NULL) {
		*err = kAudio_MemFullError;
		return NULL;
	}
	d->left = -1;
	*err = AudioFileStreamOpen(d, atdecProp, atdecPackets, hint, &d->stream);
	if (*err != noErr) {
		free(d);
		return NULL;
	}
	return d;
}

// atdecFeed queues the packets in the next bytes of the stream. eof marks the
// end: the converter then flushes instead of asking for more.
static OSStatus atdecFeed(atdec *d, const void *bytes, UInt32 n, int eof) {
	// Drop the packets the converter has taken.
	size_t pos = d->next < d->n ? (size_t)d->descs[d->next].mStartOffset : d->len;
	memmove(d->data, d->data + pos, d->len - pos);
	d->len -= pos;
	memmove(d->descs, d->descs + d->next, (d->n - d->next) * sizeof(*d->descs));
	d->n -= d->next;
	d->next = 0;
	for (size_t i = 0; i < d->n; i++) {
		d->descs[i].mStartOffset -= pos;
	}

	if (n > 0 && d->err == noErr) {
		OSStatus err = AudioFileStreamParseBytes(d->stream, n, bytes, 0);
		if (err != noErr && d->err == noErr) {
			d->err = err;
		}
	}
	if (eof) {
		d->eof = 1;
	}
	return d->err;
}

static OSStatus atdecDecode(atdec *d, int32_t *out, UInt32 frames, UInt32 *got) {
	AudioBufferList abl;
	abl.mNumberBuffers = 1;
	abl.mBuffers[0].mNumberChannels = d->in.mChannelsPerFrame;
	abl.mBuffers[0].mDataByteSize = frames * 4 * d->in.mChannelsPerFrame;
	abl.mBuffers[0].mData = out;
	*got = frames;
	OSStatus err = AudioConverterFillComplexBuffer(d->conv, atdecInput, d, got, &abl, NULL);
	return err;
}

static void atdecFree(atdec *d) {
	if (d->conv != NULL) {
		AudioConverterDispose(d->conv);
	}
	AudioFileStreamClose(d->stream);
	free(d->data);
	free(d->descs);
	free(d->pkt);
	free(d);
}
*/
import "C"

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"runtime"
	"unsafe"
)

const (
	atFrames     = 4096
	atStatusMore = C.OSStatus(0x6d6f7265)
)

// atDecoder decodes AAC (ADTS or MP4) and ALAC (MP4) with macOS AudioToolbox:
// AudioFileStream splits the stream into packets, AudioConverter decodes them.
// The C state is freed when the decoder is garbage collected.
type atDecoder struct {
	c    *C.atdec
	r    *bufio.Reader
	name string
	bits int
	in   []byte
	buf  []int32
	eof  bool
}

// newAudioToolbox starts an AAC ('a') or ALAC ('l') decoder. An 'a' stream is
// MP4 when it starts with an ftyp box, ADTS otherwise.
func newAudioToolbox(format byte, br *bufio.Reader) (Decoder, error) {
	name, hint := "alac", C.AudioFileTypeID(C.kAudioFileM4AType)
	if format == 'a' {
		name = "aac"
		if b, _ := br.Peek(8); len(b) < 8 || string(b[4:8]) != "ftyp" {
			hint = C.kAudioFileAAC_ADTSType
		}
	}
	var st C.OSStatus
	c := C.atdecNew(hint, &st)
	if c == nil {
		return nil, fmt.Errorf("%s: open stream: %s", name, osStatus(st))
	}
	d := &atDecoder{c: c, r: br, name: name, in: make([]byte, 64<<10)}
	for c.conv == nil {
		if err := d.feed(); err != nil {
			C.atdecFree(c)
			return nil, err
		}
		if d.eof && c.conv == nil {
			C.atdecFree(c)
			return nil, fmt.Errorf("%s: no audio format before the end of the stream", name)
		}
	}
	if ch := int(c.in.mChannelsPerFrame); ch < 1 || c.in.mSampleRate <= 0 {
		C.atdecFree(c)
		return nil, fmt.Errorf("%s: unsupported format, %d channels at %g Hz", name, ch, float64(c.in.mSampleRate))
	}
	d.buf = make([]int32, atFrames*int(c.in.mChannelsPerFrame))
	d.bits = 32
	if format == 'l' {
		switch c.in.mFormatFlags {
		case 1:
			d.bits = 16
		case 2:
			d.bits = 20
		case 3:
			d.bits = 24
		}
	}
	runtime.AddCleanup(d, func(p *C.atdec) { C.atdecFree(p) }, c)
	return d, nil
}

// feed passes the next chunk of the stream to the parser.
func (d *atDecoder) feed() error {
	n, err := d.r.Read(d.in)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %w", d.name, err)
	}
	if errors.Is(err, io.EOF) {
		d.eof = true
	}
	var p unsafe.Pointer
	if n > 0 {
		p = unsafe.Pointer(&d.in[0])
	}
	eof := C.int(0)
	if d.eof {
		eof = 1
	}
	if st := C.atdecFeed(d.c, p, C.UInt32(n), eof); st != 0 {
		return fmt.Errorf("%s: parse: %s", d.name, osStatus(st))
	}
	return nil
}

func (d *atDecoder) Rate() int     { return int(d.c.in.mSampleRate) }
func (d *atDecoder) Channels() int { return int(d.c.in.mChannelsPerFrame) }
func (d *atDecoder) Bits() int     { return d.bits }

func (d *atDecoder) Next() ([]int32, error) {
	ch := d.Channels()
	for {
		var got C.UInt32
		st := C.atdecDecode(d.c, (*C.int32_t)(unsafe.Pointer(&d.buf[0])), atFrames, &got)
		runtime.KeepAlive(d)
		s := d.trim(d.buf[:int(got)*ch], ch)
		switch {
		case len(s) > 0:
			return s, nil
		case st == atStatusMore:
			if d.eof {
				return nil, fmt.Errorf("%s: decoder wants data after the end of the stream", d.name)
			}
			if err := d.feed(); err != nil {
				return nil, err
			}
		case st == 0 && got == 0:
			return nil, io.EOF
		case st != 0:
			return nil, fmt.Errorf("%s: decode: %s", d.name, osStatus(st))
		}
	}
}

// trim drops the encoder's priming frames and the padding after the last
// valid frame, as the packet table gives them.
func (d *atDecoder) trim(s []int32, ch int) []int32 {
	frames := int64(len(s) / ch)
	if skip := min(int64(d.c.skip), frames); skip > 0 {
		s = s[skip*int64(ch):]
		frames -= skip
		d.c.skip -= C.int64_t(skip)
	}
	if left := int64(d.c.left); left >= 0 {
		frames = min(frames, left)
		s = s[:frames*int64(ch)]
		d.c.left -= C.int64_t(frames)
	}
	return s
}

// osStatus formats a Core Audio status as its four-character code when it is
// printable.
func osStatus(st C.OSStatus) string {
	u := uint32(st)
	b := []byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return fmt.Sprintf("OSStatus %d", int32(st))
		}
	}
	return fmt.Sprintf("OSStatus '%s'", b)
}
