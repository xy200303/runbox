package fileops

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Local development without UID switching uses the same framed protocol.
func local(dir string, uid int, in, out *os.File) (func() error, error) {
	if uid != 0 {
		return nil, os.ErrPermission
	}
	done := make(chan struct{})
	go func() { defer close(done); defer out.Close(); defer in.Close(); serve(dir, in, out) }()
	return func() error { <-done; return nil }, nil
}

type Handle struct {
	*process
	pool           *Pool
	reusable       bool
	stop           func() bool
	downloadMu     sync.Mutex // frames on this download pipe only
	downloadClosed bool
	downloadFailed bool
	once           sync.Once
	closeErr       error
	Result         Result
}

func (h *Handle) Close() error {
	h.once.Do(func() {

		if h.stop() && h.reusable && h.pool.put(h.process) {
			return
		}
		h.closeErr = h.shutdown()
	})
	return h.closeErr
}

func launch(key owner) (*process, error) {
	in, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	reader, out, err := os.Pipe()
	if err != nil {
		in.Close()
		writer.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	wait, err := spawn(ctx, key.dir, key.uid, key.group, key.gid, in, out)
	if err != nil {
		cancel()
		in.Close()
		out.Close()
		writer.Close()
		reader.Close()
		return nil, sandbox.Internal("could not start workspace process")
	}
	return &process{key: key, in: writer, out: reader, wait: wait, cancel: cancel}, nil
}

func (p *Pool) Start(ctx context.Context, dir string, uid int, req Request, body io.Reader) (*Handle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Op != Initialize && req.Op != Outputs && p.ResolveView != nil {
		v, err := p.View(dir)
		if err != nil {
			return nil, err
		}
		req.View = v
		if err = req.checkMount(); err != nil {
			return nil, err
		}
	}
	proc, err := p.take(owner{dir: dir, uid: uid, group: req.Group, gid: req.View.GID})
	if err != nil {
		return nil, err
	}
	h := &Handle{process: proc, pool: p}
	writer := proc.in
	h.stop = context.AfterFunc(ctx, func() { proc.in.Close(); proc.out.Close(); proc.cancel() })
	if err = send(writer, req); err != nil {
		h.Close()
		return nil, sandbox.Internal("workspace request failed")
	}
	if body != nil {
		w := chunks{writer}
		// Hide WriterTo so a caller cannot offer a single unbounded frame.
		_, copyErr := io.Copy(w, struct{ io.Reader }{body})
		if copyErr == nil && ctx.Err() == nil {
			copyErr = w.end()
		}
		if copyErr != nil && !errors.Is(copyErr, syscall.EPIPE) {
			h.Close()
			return nil, copyErr
		}
	}
	result, err := h.reply()
	if err != nil {
		h.Close()
		return nil, err
	}
	h.Result = result
	h.reusable = req.Op != Get && req.Op != Archive && req.Op != Outputs
	return h, nil
}

func (h *Handle) reply() (Result, error) {
	var result Result
	if err := receive(h.out, &result); err != nil {
		return result, sandbox.Internal("workspace process interrupted")
	}
	if result.Status != 0 {
		return result, sandbox.NewError(result.Status, result.Code, result.Message)
	}
	return result, nil
}

func (p *Pool) Do(ctx context.Context, dir string, uid int, req Request, body io.Reader) (Result, error) {
	h, err := p.Start(ctx, dir, uid, req, body)
	if err != nil {
		return Result{}, err
	}
	return h.Result, h.Close()
}

func (h *Handle) Collect() ([]sandbox.Output, error) {
	if _, err := h.in.Write([]byte{1}); err != nil {
		return nil, err
	}
	result, err := h.reply()
	h.reusable = err == nil
	return result.Files, err
}

func (h *Handle) ArchiveReader() io.Reader { return &stream{r: h.out} }

type Download struct {
	*io.SectionReader
	Modified time.Time
	close    func() error
}

func (d *Download) Close() error { return d.close() }
func (h *Handle) Download(release func()) *Download {
	return &Download{SectionReader: io.NewSectionReader(h, 0, h.Result.Size), Modified: h.Result.Modified, close: sync.OnceValue(func() error {
		defer release()
		h.downloadMu.Lock()
		defer h.downloadMu.Unlock()
		h.downloadClosed = true
		// End this range session before handing the worker to another request.
		// The child closes its descriptor before reading the next request.
		if !h.downloadFailed && binary.Write(h.in, binary.BigEndian, [2]int64{-1, 0}) == nil {
			h.reusable = true
		}
		return h.Close()
	})}
}

// The child keeps the same opened file throughout ranges and seeks.
func (h *Handle) ReadAt(p []byte, offset int64) (int, error) {
	h.downloadMu.Lock()
	defer h.downloadMu.Unlock()
	if h.downloadClosed || h.downloadFailed {
		return 0, os.ErrClosed
	}
	if offset < 0 {
		return 0, os.ErrInvalid
	}
	if err := binary.Write(h.in, binary.BigEndian, [2]int64{offset, int64(len(p))}); err != nil {
		h.downloadFailed = true
		return 0, err
	}
	n, err := io.ReadFull(h.out, p)
	h.downloadFailed = err != nil
	return n, err
}
