// Package cache provides expiring, replaceable state. It never owns durable
// authorization or workspace placement.
package cache

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrMiss = errors.New("cache entry not found")
var ErrUnavailable = errors.New("cache unavailable")

type Cache interface {
	Ping(context.Context) error
	Put(context.Context, string, string, time.Duration) error
	Get(context.Context, string) (string, error)
	Take(context.Context, string) (string, error)
	Count(context.Context, string, time.Duration) (int64, error)
	Close() error
}

type entry struct {
	value   string
	count   int64
	expires time.Time
}

type memory struct {
	mu      sync.Mutex
	entries map[string]entry
	sweep   time.Time
}

func Memory() Cache { return &memory{entries: make(map[string]entry)} }

func (m *memory) Ping(ctx context.Context) error { return ctx.Err() }
func (m *memory) Close() error                   { m.mu.Lock(); clear(m.entries); m.mu.Unlock(); return nil }

func (m *memory) purge(now time.Time) {
	if now.Before(m.sweep) {
		return
	}
	for k, e := range m.entries {
		if !now.Before(e.expires) {
			delete(m.entries, k)
		}
	}
	m.sweep = now.Add(time.Minute)
}

func (m *memory) Put(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ttl <= 0 {
		return ErrMiss
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.purge(now)
	m.entries[key] = entry{value: value, expires: now.Add(ttl)}
	return nil
}

func (m *memory) read(ctx context.Context, key string, take bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[key]
	if !ok || !time.Now().Before(e.expires) {
		delete(m.entries, key)
		return "", ErrMiss
	}
	if take {
		delete(m.entries, key)
	}
	return e.value, nil
}

func (m *memory) Get(ctx context.Context, key string) (string, error)  { return m.read(ctx, key, false) }
func (m *memory) Take(ctx context.Context, key string) (string, error) { return m.read(ctx, key, true) }

func (m *memory) Count(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.purge(now)
	e := m.entries[key]
	if !now.Before(e.expires) {
		e = entry{}
	}
	e.count++
	e.expires = now.Add(ttl)
	m.entries[key] = e
	return e.count, nil
}
