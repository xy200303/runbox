package executor

import (
	"strings"
	"testing"
)

func TestCappedBuffer(t *testing.T) {
	buffer := newCappedBuffer(100)
	if _, err := buffer.Write([]byte(strings.Repeat("a", 20))); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := buffer.String(); got != strings.Repeat("a", 20) {
		t.Fatalf("short stream changed: %q", got)
	}
	large := newCappedBuffer(100)
	payload := strings.Repeat("0123456789", 1000)
	if _, err := large.Write([]byte(payload)); err != nil {
		t.Fatalf("write large: %v", err)
	}
	got := large.String()
	if len(got) > 400 || !strings.Contains(got, "truncated") {
		t.Fatalf("unexpected bounded output (len %d)", len(got))
	}
	if !strings.HasPrefix(got, payload[:50]) || !strings.HasSuffix(got, payload[len(payload)-50:]) {
		t.Fatal("head or tail was not preserved")
	}

	ring := newCappedBuffer(10)
	for _, chunk := range []string{"ab", "cd", "ef", "gh"} {
		if _, err := ring.Write([]byte(chunk)); err != nil {
			t.Fatalf("ring write: %v", err)
		}
	}
	if got := ring.String(); got != "abcdefgh" {
		t.Fatalf("ring order broken: %q", got)
	}
	if _, err := ring.Write([]byte("ijkl")); err != nil {
		t.Fatalf("ring wrap: %v", err)
	}
	got = ring.String()
	if !strings.HasPrefix(got, "abcde") || !strings.HasSuffix(got, "hijkl") || !strings.Contains(got, "truncated") {
		t.Fatalf("ring wrap order broken: %q", got)
	}
}
