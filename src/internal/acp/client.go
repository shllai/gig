// Package acp implements a stateless stdio JSON-RPC 2.0 client for the
// Agent Client Protocol (ACP v1).
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sahil87/gig/internal/proc"
)

const (
	jsonRPCVersion    = "2.0"
	maxLineBytes      = 16 * 1024 * 1024
	readBufSize       = 64 * 1024
	maxStderrBytes    = 64 * 1024
	waitDelay         = 100 * time.Millisecond
	closeGrace        = 100 * time.Millisecond
	errMethodNotFound = -32601
	errAuthRequired   = -32000
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCError is a JSON-RPC error answered by the agent.
type RPCError struct {
	Method  string
	Code    int
	Message string
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("acp %s: rpc error %d: %s", e.Method, e.Code, e.Message)
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type incomingFrame struct {
	msg rpcMessage
	err error
}

// boundedBuffer keeps up to limit bytes of stderr without unbounded growth.
type boundedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		take := p
		if len(take) > rem {
			take = take[:rem]
		}
		_, _ = b.buf.Write(take)
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(bytes.TrimSpace(b.buf.Bytes()))
}

// Client is a stateless stdio JSON-RPC 2.0 connection to a single ACP child process.
type Client struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stderr     *boundedBuffer
	frames     chan incomingFrame
	closing    chan struct{}
	readerDone chan struct{}
	waitDone   chan error

	writeMu   sync.Mutex
	nextID    atomic.Int64
	closeOnce sync.Once
	closeErr  error
	exitCode  int
}

// Start launches an ACP child process isolated in its own process group.
func Start(ctx context.Context, path string, argv, env []string, cwd string) (*Client, error) {
	if len(argv) == 0 {
		return nil, errors.New("acp: empty argv")
	}
	cmd := exec.CommandContext(ctx, path, argv[1:]...)
	cmd.Args = argv
	cmd.Env = env
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.WaitDelay = waitDelay
	proc.Isolate(cmd)

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("acp: stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, fmt.Errorf("acp: stdout pipe: %w", err)
	}
	stderr := &boundedBuffer{limit: maxStderrBytes}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, fmt.Errorf("acp: start %q: %w", argv[0], err)
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()

	c := &Client{
		cmd:        cmd,
		stdin:      stdinW,
		stderr:     stderr,
		frames:     make(chan incomingFrame, 32),
		closing:    make(chan struct{}),
		readerDone: make(chan struct{}),
		waitDone:   make(chan error, 1),
	}
	go func() {
		c.waitDone <- cmd.Wait()
		close(c.waitDone)
	}()
	go c.readLoop(stdoutR)
	return c, nil
}

func (c *Client) pushFrame(f incomingFrame) bool {
	select {
	case c.frames <- f:
		return true
	case <-c.closing:
		return false
	}
}

func (c *Client) readLoop(stdout io.ReadCloser) {
	defer stdout.Close()
	defer close(c.readerDone)
	defer close(c.frames)
	r := bufio.NewReaderSize(stdout, readBufSize)
	for {
		line, err := readLineBounded(r, maxLineBytes)
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var msg rpcMessage
			if jerr := json.Unmarshal(trimmed, &msg); jerr != nil {
				c.pushFrame(incomingFrame{err: fmt.Errorf("acp: malformed JSON-RPC frame: %w", jerr)})
				return
			}
			if !c.pushFrame(incomingFrame{msg: msg}) {
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.pushFrame(incomingFrame{err: err})
			}
			return
		}
	}
}

func readLineBounded(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		buf = append(buf, frag...)
		if len(buf) > limit {
			return nil, fmt.Errorf("acp: response line exceeded %d bytes", limit)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
	}
}

// Stderr returns the captured child stderr (bounded to 64 KiB).
func (c *Client) Stderr() string {
	return c.stderr.String()
}

// ExitCode returns the child's exit status after Close has completed.
func (c *Client) ExitCode() int {
	return c.exitCode
}

// Close closes stdin, tears down the child process group if still active, and
// reaps the child process.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		close(c.closing)
		c.writeMu.Lock()
		_ = c.stdin.Close()
		c.writeMu.Unlock()

		pid := 0
		if c.cmd.Process != nil {
			pid = c.cmd.Process.Pid
		}

		var waitErr error
		select {
		case err := <-c.waitDone:
			waitErr = err
		case <-time.After(closeGrace):
			if pid > 0 {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
			waitErr = <-c.waitDone
		}
		if pid > 0 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		<-c.readerDone
		if c.cmd.ProcessState != nil {
			c.exitCode = proc.ExitStatus(c.cmd.ProcessState)
		}
		c.closeErr = waitErr
	})
	return c.closeErr
}

func (c *Client) sendFrame(payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(data)
	return err
}

func (c *Client) sendNotify(method string, params any) error {
	return c.sendFrame(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{
		JSONRPC: jsonRPCVersion,
		Method:  method,
		Params:  params,
	})
}

func (c *Client) sendReply(id json.RawMessage, result any, rpcErr *rpcError) error {
	return c.sendFrame(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result,omitempty"`
		Error   *rpcError       `json:"error,omitempty"`
	}{
		JSONRPC: jsonRPCVersion,
		ID:      id,
		Result:  result,
		Error:   rpcErr,
	})
}

func (c *Client) sendRequest(method string, params any) (int64, error) {
	id := c.nextID.Add(1)
	err := c.sendFrame(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int64  `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{
		JSONRPC: jsonRPCVersion,
		ID:      id,
		Method:  method,
		Params:  params,
	})
	return id, err
}

func matchesID(raw json.RawMessage, want int64) bool {
	if len(raw) == 0 {
		return false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return false
	}
	return n == want
}

func (c *Client) call(ctx context.Context, method string, params, out any, onNotify func(rpcMessage)) error {
	id, err := c.sendRequest(method, params)
	if err != nil {
		return c.wrapErr(method, err)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok := <-c.frames:
			if !ok {
				return c.wrapErr(method, io.EOF)
			}
			if frame.err != nil {
				return c.wrapErr(method, frame.err)
			}
			msg := frame.msg
			if matchesID(msg.ID, id) {
				if msg.Error != nil {
					return &RPCError{Method: method, Code: msg.Error.Code, Message: msg.Error.Message}
				}
				if out != nil && len(msg.Result) > 0 {
					if err := json.Unmarshal(msg.Result, out); err != nil {
						return fmt.Errorf("acp %s: decode result: %w", method, err)
					}
				}
				return nil
			}
			if len(msg.ID) > 0 && msg.Method != "" {
				_ = c.sendReply(msg.ID, nil, &rpcError{Code: errMethodNotFound, Message: "method not found"})
				continue
			}
			if onNotify != nil && msg.Method != "" {
				onNotify(msg)
			}
		}
	}
}

func (c *Client) wrapErr(method string, err error) error {
	if s := c.Stderr(); s != "" {
		return fmt.Errorf("acp %s: %w (stderr: %s)", method, err, s)
	}
	return fmt.Errorf("acp %s: %w", method, err)
}
