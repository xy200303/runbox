package executor

import (
	"fmt"
	"sync"
	"unicode/utf8"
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
	return &cappedBuffer{limit: limit, tail: make([]byte, limit-limit/2)}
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
	half = len(b.tail)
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

func (b *cappedBuffer) captured() (string, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	half := len(b.tail)
	var tail []byte
	if b.count < half {
		tail = b.tail[:b.count]
	} else {
		tail = append(append([]byte{}, b.tail[b.pos:]...), b.tail[:b.pos]...)
	}
	return string(b.head) + string(tail), b.total
}

func (b *cappedBuffer) String() string {
	kept, total := b.captured()
	return preview(kept, total, b.limit)
}

// Format once after combining the two bounded streams. A truncation marker
// is metadata and must never be included in the source byte count.
func preview(kept string, total int64, limit int) string {
	if total <= int64(limit) || limit < 2 {
		return kept
	}
	head, tail := kept[:limit/2], kept[len(kept)-(limit-limit/2):]
	for i := len(head) - 1; i >= 0 && i >= len(head)-utf8.UTFMax; i-- {
		if utf8.RuneStart(head[i]) {
			if !utf8.FullRuneInString(head[i:]) {
				head = head[:i]
			}
			break
		}
	}
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return fmt.Sprintf("%s\n…(%d bytes truncated)…\n%s", head, total-int64(len(head)+len(tail)), tail)
}
