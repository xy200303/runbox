package fileops

import (
	"archive/tar"
	"context"
	"encoding/binary"
	"io"
	"os"

	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func serve(dir string, in io.Reader, out io.Writer) {
	for serveOne(dir, in, out) {
	}
}

// A stream or an incomplete operation terminates the process. Only complete,
// successful message exchanges leave both pipes ready for another operation.
func serveOne(dir string, in io.Reader, out io.Writer) bool {
	var req Request
	if err := receive(in, &req); err != nil {
		return false
	}
	var result Result
	var err error
	origin := dir
	dir = req.View.Base(dir, req.Path)
	switch req.Op {
	case Initialize:
		err = workspace.InitDirs(dir)
	case Put:
		if req.CreateOnly {
			err = workspace.CreateUpload(dir, req.Path, &stream{r: in}, req.Limit)
			result.Created = err == nil
		} else {
			result.Created, err = workspace.WritePath(dir, req.Path, &stream{r: in}, req.Limit, req.Restricted)
		}
	case ReadText:
		result.Page, err = workspace.ReadText(dir, req.Path, req.Query, req.Limit)
	case ChangeText:
		result.Created, err = workspace.ChangeText(dir, req.Path, req.Change, req.Limit)
	case Manage:
		if req.Operation == nil {
			return false
		}
		result.Outcomes, err = req.View.Manage(origin, *req.Operation, req.Limit)
	case EditorText:
		result.Content, err = workspace.EditorText(dir, req.Path, req.Content, req.Limit)
	case Browse:
		result.Directory, err = req.View.Browse(dir, req.Path, req.Offset)
	case List:
		result.Entries, err = workspace.List(dir, req.Path)
	case Remove:
		err = workspace.Remove(dir, req.Path)
	case Get:
		var f *os.File
		f, err = workspace.OpenRegular(dir, req.Path)
		if err == nil {
			defer f.Close()
			info, e := f.Stat()
			if e != nil {
				err = e
				break
			}
			if req.Restricted {
				if !workspace.NoOtherLinks(f, info) {
					err = sandbox.Forbidden("multiple hard links not allowed")
					break
				}
				if info.Size() > req.Limit {
					err = sandbox.TooLarge("file exceeds transfer limit")
					break
				}
			}
			if send(out, Result{Size: info.Size(), Modified: info.ModTime()}) != nil {
				return false
			}
			var span [2]int64
			for binary.Read(in, binary.BigEndian, &span) == nil {
				if span == [2]int64{-1, 0} {
					return true
				}
				if span[0] < 0 || span[1] < 0 {
					return false
				}
				if _, e = io.CopyN(out, io.NewSectionReader(f, span[0], span[1]), span[1]); e != nil {
					return false
				}
			}
			return false
		}
	case Archive:
		var files []workspace.BatchFile
		files, err = workspace.BatchViewFiles(context.Background(), origin, req.Paths, req.MaxFiles, req.Limit, req.View)
		if err == nil {
			for _, f := range files {
				r, e := f.Open()
				if e != nil {
					err = e
					break
				}
				r.Close()
			}
		}
		if err == nil {
			if send(out, result) != nil {
				return false
			}
			writeArchive(chunks{out}, files)
			return false
		}
	case Outputs:
		snapshot := workspace.SnapshotOutputs(dir)
		if send(out, result) != nil {
			return false
		}
		if _, err = io.ReadFull(in, make([]byte, 1)); err != nil {
			return false
		}
		result.Files = snapshot.Collect(req.MaxFiles, req.Limit)
	default:
		err = sandbox.BadRequest("unknown workspace operation")
	}
	if err = req.decorate(&result, err); err != nil {
		result = failure(err)
	}
	return send(out, result) == nil && err == nil
}

func writeArchive(w chunks, files []workspace.BatchFile) {
	tw := tar.NewWriter(w)
	for _, f := range files {
		r, err := f.Open()
		if err != nil {
			return
		}
		err = tw.WriteHeader(&tar.Header{Name: f.Path, Mode: 0644, Size: f.Size, ModTime: f.ModTime})
		if err == nil {
			_, err = io.CopyN(tw, r, f.Size)
		}
		r.Close()
		if err != nil {
			return
		}
	}
	if tw.Close() == nil {
		_ = w.end()
	}
}
