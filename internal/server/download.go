package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// rfc5987 encodes a filename for the filename* parameter. Unlike
// url.PathEscape it also escapes characters such as apostrophes that would
// otherwise terminate the ext-value.
func rfc5987(value string) string {
	var builder strings.Builder
	for _, char := range []byte(value) {
		switch {
		case char >= 'a' && char <= 'z',
			char >= 'A' && char <= 'Z',
			char >= '0' && char <= '9',
			strings.ContainsRune("!#$&+-.^_`|~", rune(char)):
			builder.WriteByte(char)
		default:
			fmt.Fprintf(&builder, "%%%02X", char)
		}
	}
	return builder.String()
}

func attachmentHeader(name string) string {
	fallback := strings.Map(func(char rune) rune {
		if char < 0x20 || char > 0x7e || char == '"' || char == '\\' {
			return '_'
		}
		return char
	}, name)
	if strings.TrimSpace(fallback) == "" {
		fallback = "file"
	}
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", fallback, rfc5987(name))
}

// serveDownload streams a file and supports Range and HEAD when the runner
// returns an *os.File. The fallback path remains a plain stream.
func (s *Server) serveDownload(c *gin.Context, name string, reader io.ReadCloser) {
	defer reader.Close()
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", attachmentHeader(name))

	if file, ok := reader.(*os.File); ok {
		if info, err := file.Stat(); err == nil {
			http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
			if size := c.Writer.Size(); size > 0 {
				s.metrics.downloadBytes.Add(int64(size))
			}
			return
		}
	}

	c.Status(http.StatusOK)
	written, err := io.Copy(c.Writer, reader)
	if err != nil {
		s.log.Warn("stream interrupted", "path", c.Request.URL.Path, "error", err.Error())
	}
	s.metrics.downloadBytes.Add(written)
}
