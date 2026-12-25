// Package wire contains private HTTP header, multipart, and transport helpers for the Runbox Go SDK.
package wire

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// FilePart pairs a validated relative workspace path with its stream reader.
type FilePart struct {
	Path   string
	Reader io.Reader
}

// ResponseFilename extracts the decoded UTF-8 filename from Content-Disposition.
func ResponseFilename(resp *http.Response) string {
	_, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}
	if encoded := params["filename*"]; encoded != "" {
		if _, value, ok := strings.Cut(encoded, "''"); ok {
			if decoded, err := url.PathUnescape(value); err == nil {
				return decoded
			}
		}
	}
	return params["filename"]
}

// SecondsCeil rounds a positive duration up to whole seconds (minimum 1s).
func SecondsCeil(d time.Duration) int {
	seconds := int((d + time.Second - 1) / time.Second)
	if seconds <= 0 {
		return 1
	}
	return seconds
}

// WriteMultipartFiles writes the JSON manifest field followed by streamed file parts.
func WriteMultipartFiles(w *multipart.Writer, parts []FilePart) error {
	manifest := make([]map[string]string, len(parts))
	for i, f := range parts {
		manifest[i] = map[string]string{"path": f.Path}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if err := w.WriteField("manifest", string(data)); err != nil {
		return err
	}
	for _, f := range parts {
		part, err := w.CreateFormFile("files", path.Base(f.Path))
		if err != nil {
			return err
		}
		if _, err := io.Copy(part, f.Reader); err != nil {
			return err
		}
	}
	return nil
}

// AuthenticatedTransport injects pre-built authentication and identity headers into MCP sub-requests.
type AuthenticatedTransport struct {
	Base    http.RoundTripper
	Headers http.Header
}

func (t AuthenticatedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	for k, v := range t.Headers {
		if k != "Accept" {
			cloned.Header[k] = v
		}
	}
	return t.Base.RoundTrip(cloned)
}
