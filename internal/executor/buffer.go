package executor

import (
	"fmt"
	"sync"
)

// cappedBuffer keeps the first and last half of a stream up to limit bytes.
// It bounds memory and stays O(1) per byte even when a command prints
// gigabytes: the tail is a ring, not a slice that is recopied on every write.
type cappedBuffer struct {
	mu    sync.Mutex
	limit int
	head  []byte
	tail  []byte
	pos   int
	count int
	total int64
}

func newCappedBuffer(limit int) *cappedBuffer {
	if limit < 2 {
		limit = 2
	}
	return &cappedBuffer{limit: limit, tail: make([]byte, limit/2)}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	written := len(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.total += int64(written)
	half := b.limit / 2
	if len(b.head) < half {
		take := half - len(b.head)
		if take > len(p) {
			take = len(p)
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	for len(p) > 0 {
		copied := copy(b.tail[b.pos:], p)
		b.pos = (b.pos + copied) % half
		p = p[copied:]
		if b.count < half {
			b.count += copied
			if b.count > half {
				b.count = half
			}
		}
	}
	return written, nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	half := b.limit / 2
	var tail []byte
	if b.count < half {
		tail = b.tail[:b.count]
	} else {
		tail = append(append([]byte{}, b.tail[b.pos:]...), b.tail[:b.pos]...)
	}
	kept := append(append([]byte{}, b.head...), tail...)
	if b.total <= int64(b.limit) {
		return string(kept)
	}
	return fmt.Sprintf("%s\n…(%d bytes truncated)…\n%s", b.head, b.total-int64(len(kept)), tail)
}
