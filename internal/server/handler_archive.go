package server

import (
	"archive/tar"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// handleBatchDownload streams the requested workspace files as a tar archive.
// Paths are relative to the caller's workspace and may name files or
// directories.
func (s *Server) handleBatchDownload(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	files, err := s.runner.BatchFiles(c.Request.Context(), identity, c.QueryArray("path"))
	if err != nil {
		s.fail(c, err)
		return
	}

	c.Header("Content-Type", "application/x-tar")
	c.Header("Content-Disposition", attachmentHeader("runbox-files.tar"))
	c.Status(http.StatusOK)

	writer := tar.NewWriter(c.Writer)
	var written int64
	for _, file := range files {
		reader, openErr := file.Open()
		if openErr != nil {
			s.log.Warn("batch download skipped file", "path", file.Path, "error", openErr.Error())
			break
		}
		header := &tar.Header{
			Name:    file.Path,
			Mode:    0o644,
			Size:    file.Size,
			ModTime: file.ModTime,
		}
		if writeErr := writer.WriteHeader(header); writeErr != nil {
			reader.Close()
			s.log.Warn("batch download header failed", "path", file.Path, "error", writeErr.Error())
			break
		}
		copied, copyErr := io.Copy(writer, reader)
		reader.Close()
		written += copied
		if copyErr != nil {
			s.log.Warn("batch download interrupted", "path", file.Path, "error", copyErr.Error())
			break
		}
	}
	if closeErr := writer.Close(); closeErr != nil {
		s.log.Warn("batch download close failed", "error", closeErr.Error())
	}
	s.metrics.downloadBytes.Add(written)
}
