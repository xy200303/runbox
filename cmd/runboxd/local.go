package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/node"
)

func localSocket(state string) string { return filepath.Join(state, "admin.sock") }

// This socket lives inside the private state directory. There is no equivalent
// on either TCP listener, even for an authenticated administrator.
func localControl(state string, tokens *auth.Service, ctrl *node.Controller) (func(), error) {
	path := localSocket(state)
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("unexpected local control path")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			conn.Close()
			return nil, errors.New("local control socket already active")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	if ctrl != nil {
		mux.HandleFunc("POST /rotate", func(w http.ResponseWriter, r *http.Request) {
			id, err := ctrl.RotateSigningKey(r.Context())
			if err != nil {
				http.Error(w, "signing rotation unavailable", http.StatusConflict)
				return
			}
			_, _ = io.WriteString(w, id)
		})
	}
	for op, fn := range map[string]func(string) (string, error){"show": tokens.Claim, "reset": tokens.Reset} {
		mux.HandleFunc("POST /"+op, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			secret, err := fn(state)
			if err != nil {
				http.Error(w, "credential unavailable", http.StatusConflict)
				return
			}
			_, _ = io.WriteString(w, secret)
		})
	}
	srv := &http.Server{Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 4096}
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(listener) }()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
		<-done
	}, nil
}

func adminCommand(args []string) error {
	if len(args) != 3 || !(args[1] == "token" && (args[2] == "show" || args[2] == "reset") || args[1] == "signing" && args[2] == "rotate") {
		return errors.New("usage: runboxd admin token show|reset or runboxd admin signing rotate")
	}
	root := os.Getenv("RUNBOX_ROOT")
	if root == "" {
		root = ".runbox"
	}
	path := localSocket(filepath.Join(root, "state"))
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Post("http://local/"+args[2], "application/octet-stream", nil)
	if err != nil {
		return errors.New("cannot reach local management socket, check RUNBOX_ROOT and that management is running")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if args[1] == "signing" {
			return errors.New("rotation requires a controller and no outstanding overlap window")
		}
		return errors.New("credential unavailable or already claimed")
	}
	value, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	fmt.Println(string(value))
	return nil
}
