package cache

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryConsumptionIsAtomic(t *testing.T) {
	c := Memory()
	defer c.Close()
	ctx := t.Context()
	if err := c.Put(ctx, "ticket", "content", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, err := c.Get(ctx, "ticket"); err != nil || v != "content" {
		t.Fatal(v, err)
	}
	results := make(chan error, 64)
	for range cap(results) {
		go func() {
			v, err := c.Take(ctx, "ticket")
			if err == nil && v != "content" {
				err = errors.New("wrong value")
			}
			results <- err
		}()
	}
	count := 0
	for range cap(results) {
		if err := <-results; err == nil {
			count++
		} else if !errors.Is(err, ErrMiss) {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatalf("%d successful takes", count)
	}
}

func TestMemoryExpirationAndCancellation(t *testing.T) {
	c := Memory()
	defer c.Close()
	ctx := t.Context()
	if err := c.Put(ctx, "key", "v", time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	if _, err := c.Take(ctx, "key"); !errors.Is(err, ErrMiss) {
		t.Fatal(err)
	}
	if err := c.Put(ctx, "key", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Take(canceled, "key"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if v, err := c.Take(ctx, "key"); err != nil || v != "v" {
		t.Fatal(v, err)
	}
	for i := range int64(12) {
		if n, err := c.Count(ctx, "counter", time.Minute); n != i+1 || err != nil {
			t.Fatal(n, err)
		}
	}
}
