// Package audio plays interleaved 32-bit PCM through a macOS AudioQueue.
//
// The queue pulls audio from a Go callback on its own thread. Samples are
// signed 32-bit integers, left-justified, so 16- and 24-bit sources keep their
// exact values.
package audio

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreFoundation
#include <AudioToolbox/AudioToolbox.h>
#include <stdint.h>

extern void goAudioFill(uintptr_t handle, void *data, uint32_t capacity);

static void audioCallback(void *user, AudioQueueRef q, AudioQueueBufferRef b) {
	goAudioFill((uintptr_t)user, b->mAudioData, b->mAudioDataBytesCapacity);
	b->mAudioDataByteSize = b->mAudioDataBytesCapacity;
	AudioQueueEnqueueBuffer(q, b, 0, NULL);
}

static OSStatus audioNew(double rate, uint32_t channels, uintptr_t handle, AudioQueueRef *q) {
	AudioStreamBasicDescription f = {0};
	f.mSampleRate = rate;
	f.mFormatID = kAudioFormatLinearPCM;
	f.mFormatFlags = kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked;
	f.mBitsPerChannel = 32;
	f.mChannelsPerFrame = channels;
	f.mBytesPerFrame = 4 * channels;
	f.mFramesPerPacket = 1;
	f.mBytesPerPacket = f.mBytesPerFrame;
	return AudioQueueNewOutput(&f, audioCallback, (void *)handle, NULL, NULL, 0, q);
}

// audioPrime allocates the buffers and fills them once, so playback starts
// with audio already queued.
static OSStatus audioPrime(AudioQueueRef q, uint32_t n, uint32_t bytes, uintptr_t handle) {
	for (uint32_t i = 0; i < n; i++) {
		AudioQueueBufferRef b;
		OSStatus err = AudioQueueAllocateBuffer(q, bytes, &b);
		if (err != noErr) {
			return err;
		}
		audioCallback((void *)handle, q, b);
	}
	return noErr;
}
*/
import "C"

import (
	"fmt"
	"runtime/cgo"
	"sync"
	"unsafe"
)

// Format is the shape of the PCM an Output plays.
type Format struct {
	Rate     int
	Channels int
}

// FillFunc fills dst with interleaved samples. It runs on the audio thread and
// must not block; it writes silence when it has nothing to play.
type FillFunc func(dst []int32)

const (
	numBuffers   = 3
	bufferMillis = 50
)

// Output is an open AudioQueue.
type Output struct {
	Format Format

	mu      sync.Mutex
	q       C.AudioQueueRef
	handle  cgo.Handle
	running bool
	closed  bool
}

// Latency is roughly how far ahead of the speakers the fill callback runs.
func (o *Output) Latency() int {
	return o.Format.Rate * bufferMillis * numBuffers / 1000
}

// Open creates a stopped output that pulls audio from fill.
func Open(f Format, fill FillFunc) (*Output, error) {
	if f.Rate <= 0 || f.Channels <= 0 {
		return nil, fmt.Errorf("audio: bad format %+v", f)
	}
	o := &Output{Format: f}
	o.handle = cgo.NewHandle(fill)
	//nolint:gocritic // dupSubExpr misreads cgo's rewrite of this call
	if st := C.audioNew(C.double(f.Rate), C.uint32_t(f.Channels), C.uintptr_t(o.handle), &o.q); st != 0 {
		o.handle.Delete()
		return nil, fmt.Errorf("audio: AudioQueueNewOutput: OSStatus %d", int32(st))
	}
	bytes := f.Rate * bufferMillis / 1000 * f.Channels * 4
	if st := C.audioPrime(o.q, numBuffers, C.uint32_t(bytes), C.uintptr_t(o.handle)); st != 0 {
		C.AudioQueueDispose(o.q, C.true)
		o.handle.Delete()
		return nil, fmt.Errorf("audio: AudioQueueAllocateBuffer: OSStatus %d", int32(st))
	}
	return o, nil
}

// Start starts or resumes playback.
func (o *Output) Start() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || o.running {
		return nil
	}
	if st := C.AudioQueueStart(o.q, nil); st != 0 {
		return fmt.Errorf("audio: AudioQueueStart: OSStatus %d", int32(st))
	}
	o.running = true
	return nil
}

// Pause pauses playback; Start resumes it.
func (o *Output) Pause() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || !o.running {
		return
	}
	C.AudioQueuePause(o.q)
	o.running = false
}

// Close stops playback at once and frees the queue.
func (o *Output) Close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	o.closed = true
	o.running = false
	C.AudioQueueStop(o.q, C.true)
	C.AudioQueueDispose(o.q, C.true)
	o.handle.Delete()
}

//export goAudioFill
func goAudioFill(handle C.uintptr_t, data unsafe.Pointer, capacity C.uint32_t) {
	fill, ok := cgo.Handle(handle).Value().(FillFunc)
	if !ok {
		return
	}
	fill(unsafe.Slice((*int32)(data), int(capacity)/4))
}
