//go:build windows

package docker

import (
	"context"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
)

func normalizeWindowsPipePath(raw string) string {
	p := strings.TrimSpace(raw)
	p = strings.TrimPrefix(p, "npipe://")
	p = strings.ReplaceAll(p, "/", `\`)
	if !strings.HasPrefix(p, `\\.\pipe\`) {
		p = `\\.\pipe\` + strings.TrimLeft(p, `\.`)
	}
	return p
}

func dialNamedPipe(ctx context.Context, rawPipe string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, normalizeWindowsPipePath(rawPipe))
}
