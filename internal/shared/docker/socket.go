package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DialContainerSocket opens a persistent HTTP/WebSocket-capable net.Conn to
// socketPath inside dockerID over Docker Engine's hijacked vsock/named-pipe
// stream (running `runbox-exec --dial <socketPath>` with Tty: false).
func (d *DockerClient) DialContainerSocket(ctx context.Context, dockerID, socketPath string) (net.Conn, error) {
	if d.dialRaw == nil {
		return nil, errors.New("docker raw stream dialer unavailable")
	}
	createPayload, err := json.Marshal(map[string]any{
		"AttachStdin":  true,
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          false,
		"Cmd":          []string{"/usr/local/bin/runbox-exec", "--dial", socketPath},
	})
	if err != nil {
		return nil, err
	}
	execReq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/containers/"+url.PathEscape(dockerID)+"/exec", bytes.NewReader(createPayload))
	if err != nil {
		return nil, err
	}
	execReq.Header.Set("Content-Type", "application/json")
	execResp, err := d.http.Do(execReq)
	if err != nil {
		return nil, err
	}
	defer execResp.Body.Close()
	if execResp.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(io.LimitReader(execResp.Body, 4096))
		return nil, fmt.Errorf("docker exec create failed (HTTP %d): %s", execResp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(execResp.Body).Decode(&created); err != nil || created.ID == "" {
		return nil, errors.New("invalid docker exec create response")
	}

	rawConn, hostHeader, err := d.dialRaw(ctx)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(deadline)
	} else {
		_ = rawConn.SetDeadline(time.Now().Add(10 * time.Second))
	}

	startBody := []byte(`{"Detach":false,"Tty":false}`)
	upgradeReq := fmt.Sprintf(
		"POST /exec/%s/start HTTP/1.1\r\n"+
			"Host: %s\r\n"+
			"Content-Type: application/json\r\n"+
			"Content-Length: %d\r\n"+
			"Connection: Upgrade\r\n"+
			"Upgrade: tcp\r\n\r\n",
		url.PathEscape(created.ID), hostHeader, len(startBody),
	)
	if _, err := io.WriteString(rawConn, upgradeReq); err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	if _, err := rawConn.Write(startBody); err != nil {
		_ = rawConn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(rawConn, 32<<10)
	upResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("docker exec start upgrade failed: %w", err)
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols && upResp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(upResp.Body, 4096))
		_ = upResp.Body.Close()
		_ = rawConn.Close()
		return nil, fmt.Errorf("docker exec start returned HTTP %d: %s", upResp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_ = rawConn.SetDeadline(time.Time{})
	return &dockerStdcopyConn{Conn: rawConn, br: br}, nil
}

// dockerStdcopyConn demultiplexes Docker's 8-byte Tty:false stdcopy stdout frames
// on Read while writing raw unframed bytes to stdin on Write.
type dockerStdcopyConn struct {
	net.Conn
	br        *bufio.Reader
	remStdout int
	hdr       [8]byte
}

func (c *dockerStdcopyConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for c.remStdout == 0 {
		if _, err := io.ReadFull(c.br, c.hdr[:]); err != nil {
			return 0, err
		}
		streamType := c.hdr[0]
		frameLen := int(binary.BigEndian.Uint32(c.hdr[4:8]))
		if frameLen < 0 || frameLen > 64<<20 {
			return 0, fmt.Errorf("invalid docker stdcopy frame length %d", frameLen)
		}
		if frameLen == 0 {
			continue
		}
		if streamType == 1 {
			c.remStdout = frameLen
			break
		}
		if _, err := io.CopyN(io.Discard, c.br, int64(frameLen)); err != nil {
			return 0, err
		}
	}
	toRead := len(p)
	if toRead > c.remStdout {
		toRead = c.remStdout
	}
	n, err := c.br.Read(p[:toRead])
	c.remStdout -= n
	return n, err
}
