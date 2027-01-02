package runbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRunSendsOutputOptionsAndDecodesLog(t *testing.T) {
	var sent Command
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/exec" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"exit_code":0,"stdout":"preview","files":[],"queue_ms":0,"log_path":".logs/exec_x.log","output_lines":7,"output_bytes":4096,"output_truncated":true,"log_truncated":true}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Run(context.Background(), ExecRequest{
		Command:         "true",
		Timeout:         time.Second,
		MaxOutputLines:  3,
		MaxOutputTokens: 2048,
		OutputLog:       ".logs/exec_x.log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sent.MaxOutputLines != 3 || sent.MaxOutputTokens != 2048 || sent.OutputLog != ".logs/exec_x.log" {
		t.Fatalf("request options = %+v", sent)
	}
	if result.LogPath != ".logs/exec_x.log" || result.OutputLines != 7 || result.OutputBytes != 4096 ||
		!result.OutputTruncated || !result.LogTruncated {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunMultipartSendsOutputOptions(t *testing.T) {
	var form map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("multipart: %v", err)
			return
		}
		form = map[string]string{
			"max_output_lines":  r.FormValue("max_output_lines"),
			"max_output_tokens": r.FormValue("max_output_tokens"),
			"output_log":        r.FormValue("output_log"),
		}
		file, _, err := r.FormFile("files")
		if err != nil {
			t.Errorf("form file: %v", err)
			return
		}
		_ = file.Close()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"exit_code":0,"stdout":"ok","files":[]}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Run(context.Background(), ExecRequest{
		Command:         "true",
		Files:           []FileUpload{{Path: "files/in.txt", Reader: strings.NewReader("x"), Size: 1}},
		MaxOutputLines:  4,
		MaxOutputTokens: 1024,
		OutputLog:       "work/exec.log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if form["max_output_lines"] != "4" || form["max_output_tokens"] != "1024" || form["output_log"] != "work/exec.log" {
		t.Fatalf("multipart options = %+v", form)
	}
}

func TestRunDecodesOutputLogFromError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"code":"timeout","message":"command timed out","log_path":".logs/exec_y.log","output_lines":3,"output_bytes":24,"output_truncated":true}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Run(context.Background(), ExecRequest{Command: "true", MaxOutputLines: 2})
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Code != "timeout" {
		t.Fatalf("err = %#v", err)
	}
	if apiErr.LogPath != ".logs/exec_y.log" || apiErr.OutputLines != 3 || apiErr.OutputBytes != 24 || !apiErr.OutputTruncated {
		t.Fatalf("error metadata = %+v", apiErr)
	}
}

func TestRunDecodesLateFailureOutputLog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"error":{"code":"timeout","message":"command timed out","log_path":".logs/exec_z.log","output_lines":5,"output_bytes":40,"output_truncated":true},"status":409}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Run(context.Background(), ExecRequest{Command: "true", MaxOutputLines: 2})
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Code != "timeout" {
		t.Fatalf("err = %#v", err)
	}
	if apiErr.LogPath != ".logs/exec_z.log" || apiErr.OutputLines != 5 || apiErr.OutputBytes != 40 || !apiErr.OutputTruncated {
		t.Fatalf("error metadata = %+v", apiErr)
	}
}
