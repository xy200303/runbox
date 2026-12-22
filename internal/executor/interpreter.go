package executor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/resource"
)

var ErrInterpreterClosed = errors.New("interpreter exited")
var ErrRuntimeUnavailable = errors.New("interpreter unavailable")

// The request pipe is fd 3. Stdin is /dev/null, so reads by a command cannot
// consume a subsequent request. The unique boundary frames output, it never
// authenticates a request. Interpreters run under the workspace credentials.
const shellLoop = `
while IFS= read -r -d '' -u 3 __rb_frame && IFS= read -r -d '' -u 3 __rb_source; do
  builtin printf '\036%s999\037' "$__rb_frame"
  builtin eval -- "$__rb_source" 3<&-
  builtin printf '\036%s%03d\037' "$__rb_frame" "$?"
done
`
const pythonLoop = `
import json, os, sys, traceback
scope = {"__name__": "__main__", "__package__": None}
with os.fdopen(3, "rb") as source:
    for line in source:
        tag, code = json.loads(line)
        os.write(1, ("\036"+tag+"999\037").encode())
        status = 0
        try:
            exec(compile(code, "<session>", "exec"), scope, scope)
        except SystemExit:
            raise
        except BaseException:
            status = 1
            traceback.print_exc()
        sys.stdout.flush()
        sys.stderr.flush()
        os.write(1, ("\036"+tag+str(status).zfill(3)+"\037").encode())
`
const nodeLoop = `
(async () => {
  const fs = require('node:fs');
  const vm = require('node:vm');
  const readline = require('node:readline');
  const input = fs.createReadStream(null, {fd: 3});
  const lines = readline.createInterface({input, crlfDelay: Infinity});
  globalThis.require = require;
  for await (const line of lines) {
    const [tag, code] = JSON.parse(line);
    process.stdout.write('\x1e'+tag+'999\x1f');
    let status = '000';
    try {
      await vm.runInThisContext(code, {filename: '<session>'});
    } catch (err) {
      status = '001';
      console.error(err);
    }
    await new Promise(resolve => process.stderr.write('', resolve));
    process.stdout.write('\x1e'+tag+status+'\x1f');
  }
})().catch(() => process.exit(1))
`

func InterpreterCommand(language string) (string, []string, error) {
	if runtime.GOOS != "linux" {
		return "", nil, ErrRuntimeUnavailable
	}
	var name string
	var args []string
	switch language {
	case "shell":
		name, args = "bash", []string{"--noprofile", "--norc", "-c", shellLoop}
	case "python":
		name, args = "python3", []string{"-u", "-c", pythonLoop}
	case "node":
		name, args = "node", []string{"-e", nodeLoop}
	default:
		return "", nil, ErrRuntimeUnavailable
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", nil, ErrRuntimeUnavailable
	}
	return path, args, nil
}

// Interpreter has one owner for the request/response stream. Close may be
// called concurrently by the lifetime deadline, process waiter or owner.
type Interpreter struct {
	language      string
	input, output *os.File
	reader        *bufio.Reader
	limit, pid    int
	once          sync.Once
	exited        chan struct{}
}

func StartInterpreter(spec Spec, language string) (*Interpreter, error) {
	path, args, err := InterpreterCommand(language)
	if err != nil {
		return nil, err
	}
	template := commandFor(spec.UID, spec.UID > 0, spec.Dir, "", spec.mirrorEnv())
	cmd := exec.Command(path, args...)
	cmd.Dir, cmd.Env, cmd.SysProcAttr = template.Dir, template.Env, template.SysProcAttr
	release, err := resource.BindGroup(cmd, spec.Group)
	if err != nil {
		return nil, err
	}
	defer release()
	source, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer source.Close()
	out, sink, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	defer sink.Close()
	cmd.ExtraFiles = []*os.File{source}
	cmd.Stdout, cmd.Stderr = sink, sink
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	p := &Interpreter{language: language, input: in, output: out, reader: bufio.NewReaderSize(out, 32768), pid: cmd.Process.Pid, limit: spec.MaxStdout, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		p.stop()
		close(p.exited)
	}()
	return p, nil
}

func (p *Interpreter) Done() <-chan struct{} { return p.exited }
func (p *Interpreter) stop() {
	p.once.Do(func() {
		_ = killProcessTree(p.pid)
		_ = p.input.Close()
		_ = p.output.Close()
	})
}
func (p *Interpreter) Close() {
	p.stop()
	<-p.exited
}

// ReadSlice never grows with the length of an output line. Discard anything
// written between calls, including late background output from the prior call.
func (p *Interpreter) frame(tag []byte, dst io.Writer) (int, error) {
	for {
		part, err := p.reader.ReadSlice(0x1e)
		if err == bufio.ErrBufferFull {
			_, _ = dst.Write(part)
			continue
		}
		if err != nil {
			return 0, err
		}
		_, _ = dst.Write(part[:len(part)-1])
		tail, err := p.reader.Peek(len(tag) + 4)
		if err != nil {
			return 0, err
		}
		if bytes.HasPrefix(tail, tag) && tail[len(tag)+3] == 0x1f {
			n, err := strconv.Atoi(string(tail[len(tag) : len(tag)+3]))
			if err == nil && n >= 0 && (n <= 255 || n == 999) {
				_, _ = p.reader.Discard(len(tail))
				return n, nil
			}
		}
		_, _ = dst.Write([]byte{0x1e})
	}
}

func (p *Interpreter) exchange(code string) (*Result, error) {
	start := time.Now()
	tag := rand.Text()
	var packet []byte
	if p.language == "shell" {
		packet = []byte(tag + "\x00" + code + "\x00")
	} else {
		packet, _ = json.Marshal([2]string{tag, code})
		packet = append(packet, '\n')
	}
	// A previous command can have left a writer in the background. Drain
	// concurrently so large input and a full output pipe cannot deadlock.
	sent := make(chan error, 1)
	go func() { _, err := p.input.Write(packet); sent <- err }()
	n, err := p.frame([]byte(tag), io.Discard)
	if err != nil || n != 999 {
		return nil, ErrInterpreterClosed
	}
	if err = <-sent; err != nil {
		return nil, ErrInterpreterClosed
	}
	capture := newCappedBuffer(p.limit)
	n, err = p.frame([]byte(tag), capture)
	if err != nil || n == 999 {
		return nil, ErrInterpreterClosed
	}
	return &Result{ExitCode: n, Combined: capture.String(), Duration: time.Since(start)}, nil
}

func (p *Interpreter) Run(ctx context.Context, code string) (*Result, error) {
	cancel := context.AfterFunc(ctx, p.stop)
	result, err := p.exchange(code)
	if !cancel() || ctx.Err() != nil {
		p.stop()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrTimeout
		}
		return nil, ErrCanceled
	}
	if err != nil {
		p.stop()
	}
	return result, err
}
