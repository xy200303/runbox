package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/xy200303/runbox/internal/workspace"
)

func TestTextAPI(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	const path = "/v1/text?path=src/main.py"
	type result struct {
		status int
		body   string
	}
	call := func(method, url, caller, body string) result {
		req, err := http.NewRequest(method, ts.URL+url, strings.NewReader(body))
		if err != nil {
			t.Error(err)
			return result{}
		}
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Runbox-Identity", caller)
		if method == "PATCH" {
			req.Header.Set("Content-Type", "application/json")
		} else {
			req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Error(err)
			return result{}
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Error(err)
		}
		if resp.Header.Get("ETag") != "" {
			t.Error("unexpected ETag on text response")
		}
		return result{resp.StatusCode, string(raw)}
	}
	expect := func(r result, want int) result {
		t.Helper()
		if r.status != want {
			t.Fatalf("want %d, got %+v", want, r)
		}
		return r
	}
	expect(call("GET", path, "", ""), 400)
	expect(call("PUT", "/v1/text?path=../main", "alice", "x"), 400)
	expect(call("PUT", path, "alice", "x\x00"), 415)
	expect(call("PATCH", path, "alice", `{"edits":[{"old_text":"a","new_text":"b"}]}`), 404)
	expect(call("PUT", path, "alice", "initial"), 201)
	expect(call("PUT", path, "alice", "a\r\n中文\nb\nb\n"), 200)
	expect(call("GET", path, "bob", ""), 404)
	resp := expect(call("GET", path+"&start_line=2&end_line=3&max_bytes=7", "alice", ""), 200)
	var page workspace.TextPage
	if err := json.Unmarshal([]byte(resp.body), &page); err != nil || page.Content != "中文\n" || page.NextByte != 10 || page.TotalLines != 4 || page.StartLine != 2 || page.EndLine != 2 {
		t.Fatalf("unexpected page %+v %v", page, err)
	}
	expect(call("GET", path+"&offset=4", "alice", ""), 400)
	expect(call("PATCH", path, "alice", `{"edits":[{"old_text":"a","new_text":"z"},{"old_text":"b","new_text":"c"}]}`), 409)
	expect(call("PATCH", path, "alice", `{"edits":[{"old_text":"a"}]}`), 400)
	expect(call("PATCH", path, "alice", `{"edits":[]}`), 400)
	expect(call("PATCH", path, "alice", `{"edits":[`+strings.Repeat("{},", 64)+`{}]}`), 400)
	expect(call("PATCH", path, "alice", `{"edits":[{"old_text":"a","new_text":"b"}]}{}`), 400)
	patch := `{"edits":[{"old_text":"a","new_text":"b"},{"start_line":4,"old_text":"b","new_text":"done"}]}`
	expect(call("PATCH", path, "alice", patch), 200)
	read := func() string {
		return expect(call("GET", "/v1/path?path=src/main.py", "alice", ""), 200).body
	}
	if got := read(); got != "b\r\n中文\nb\ndone\n" {
		t.Fatalf("stored %q", got)
	}

	// Two writers can both succeed. The last complete write wins.
	results := make(chan result, 2)
	for _, content := range []string{"one", "two"} {
		go func() { results <- call("PUT", path, "alice", content) }()
	}
	expect(<-results, 200)
	expect(<-results, 200)
	if got := read(); got != "one" && got != "two" {
		t.Fatalf("unexpected concurrent write result %q", got)
	}
	expect(call("PUT", path, "alice", ""), 200)
	if got := read(); got != "" {
		t.Fatalf("expected empty file, got %q", got)
	}
}
