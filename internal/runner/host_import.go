package runner

import (
	"context"

	"github.com/xy200303/runbox/internal/identity"
)

func withVerifiedImport(ctx context.Context, key, namespace string) (context.Context, error) {
	return identity.WithVerified(ctx, key, namespace, 0)
}
