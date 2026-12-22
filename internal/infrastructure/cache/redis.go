package cache

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

type remote struct {
	client *redis.Client
	prefix string
}

func Redis(ctx context.Context, url, scope string) (Cache, error) {
	opts, err := redis.ParseURL(url)
	if err != nil || scope == "" {
		return nil, errors.New("invalid Redis configuration")
	}
	// An interrupted GETDEL must not be replayed.
	opts.MaxRetries = -1
	opts.DialTimeout = 3 * time.Second
	opts.ReadTimeout = 3 * time.Second
	opts.WriteTimeout = 3 * time.Second
	opts.ContextTimeoutEnabled = true
	r := &remote{client: redis.NewClient(opts), prefix: "runbox:" + scope + ":"}
	if err := r.Ping(ctx); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

func (r *remote) Ping(ctx context.Context) error {
	if r.client.Ping(ctx).Err() != nil {
		return ErrUnavailable
	}
	return nil
}
func (r *remote) Close() error { return r.client.Close() }
func (r *remote) Put(ctx context.Context, key, value string, ttl time.Duration) error {
	if ttl <= 0 {
		return ErrMiss
	}
	if err := r.client.Set(ctx, r.prefix+key, value, ttl).Err(); err != nil {
		return ErrUnavailable
	}
	return nil
}
func result(value string, err error) (string, error) {
	if errors.Is(err, redis.Nil) {
		return "", ErrMiss
	}
	if err != nil {
		return "", ErrUnavailable
	}
	return value, nil
}
func (r *remote) Get(ctx context.Context, key string) (string, error) {
	return result(r.client.Get(ctx, r.prefix+key).Result())
}
func (r *remote) Take(ctx context.Context, key string) (string, error) {
	return result(r.client.GetDel(ctx, r.prefix+key).Result())
}
func (r *remote) Count(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	p := r.client.TxPipeline()
	n := p.Incr(ctx, r.prefix+key)
	p.Expire(ctx, r.prefix+key, ttl)
	if _, err := p.Exec(ctx); err != nil {
		return 0, ErrUnavailable
	}
	return n.Val(), nil
}
