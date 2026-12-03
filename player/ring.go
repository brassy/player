package player

import (
	"errors"
	"sync"
)

// errAborted is returned to a writer whose track was flushed.
var errAborted = errors.New("player: track flushed")

// ring is a bounded sample FIFO. The decoder blocks on write while it is full;
// the audio callback reads without blocking.
type ring struct {
	mu      sync.Mutex
	cond    *sync.Cond
	buf     []int32
	r, n    int
	eof     bool // no more writes will come
	aborted bool
}

func newRing(size int) *ring {
	b := &ring{buf: make([]int32, size)}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// write appends all of p, waiting for room.
func (b *ring) write(p []int32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(p) > 0 {
		for b.n == len(b.buf) && !b.aborted {
			b.cond.Wait()
		}
		if b.aborted {
			return errAborted
		}
		w := (b.r + b.n) % len(b.buf)
		k := min(len(p), len(b.buf)-b.n, len(b.buf)-w)
		copy(b.buf[w:w+k], p[:k])
		b.n += k
		p = p[k:]
	}
	return nil
}

// read copies up to len(p) samples without blocking.
func (b *ring) read(p []int32) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for len(p) > 0 && b.n > 0 {
		k := min(len(p), b.n, len(b.buf)-b.r)
		copy(p[:k], b.buf[b.r:b.r+k])
		b.r = (b.r + k) % len(b.buf)
		b.n -= k
		p = p[k:]
		total += k
	}
	if total > 0 {
		b.cond.Broadcast()
	}
	return total
}

// close marks the end of the data.
func (b *ring) close() {
	b.mu.Lock()
	b.eof = true
	b.mu.Unlock()
}

// abort drops the data and fails pending writes.
func (b *ring) abort() {
	b.mu.Lock()
	b.aborted, b.eof, b.n = true, true, 0
	b.cond.Broadcast()
	b.mu.Unlock()
}

// drained reports that the data has ended and all of it was read.
func (b *ring) drained() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.eof && b.n == 0
}

// fill returns the samples buffered and the capacity.
func (b *ring) fill() (n, size int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.n, len(b.buf)
}
