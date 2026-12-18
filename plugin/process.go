package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"db-g/plugin/protocol"
)

const (
	maxProtocolLine = 16 << 20
	maxLogLine      = 1 << 20
	stopTimeout     = 2 * time.Second
)

// LogFunc 接收插件宿主的诊断日志；由 main 接到 app.Log*，插件包不 import app。
// level 为 debug/info/warn/error。
type LogFunc func(level, msg string, kv ...any)

type callResult struct {
	msg protocol.Message
	err error
}

type process struct {
	manager  *Manager
	manifest Manifest
	exe      string

	cmd   *exec.Cmd
	stdin io.WriteCloser
	enc   *json.Encoder

	writeMu sync.Mutex

	startMu  sync.Mutex
	started  bool
	startErr error

	nextID atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan callResult
	streams map[int64]func(protocol.StreamChunk) error

	dead     chan struct{}
	deadOnce sync.Once
	exitErr  error

	done     chan struct{}
	stopOnce sync.Once
}

func newProcess(m *Manager, manifest Manifest) *process {
	exe := filepath.Join(manifest.Dir, manifest.Entrypoint)
	return &process{
		manager:  m,
		manifest: manifest,
		exe:      exe,
		pending:  map[int64]chan callResult{},
		streams:  map[int64]func(protocol.StreamChunk) error{},
		dead:     make(chan struct{}),
		done:     make(chan struct{}),
	}
}

// ensure 启动进程并完成握手；并发调用只启动一次，失败后由 Manager 丢弃该进程。
func (p *process) ensure(ctx context.Context) error {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	if p.started {
		return nil
	}
	if p.startErr != nil {
		return p.startErr
	}
	if p.isDead() {
		return p.deadError()
	}
	if err := p.start(ctx); err != nil {
		p.startErr = err
		return err
	}
	p.started = true
	return nil
}

func (p *process) start(ctx context.Context) error {
	cmd := exec.Command(p.exe, "--stdio")
	cmd.Dir = p.manifest.Dir
	cmd.Env = pluginEnv()
	hidePluginWindow(cmd)

	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		_ = errR.Close()
		_ = errW.Close()
		return fmt.Errorf("plugin %s: stdin: %w", p.manifest.ID, err)
	}
	cmd.Stdout = outW
	cmd.Stderr = errW
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = outR.Close()
		_ = outW.Close()
		_ = errR.Close()
		_ = errW.Close()
		return fmt.Errorf("plugin %s: start: %w", p.manifest.ID, err)
	}
	p.cmd = cmd
	p.stdin = stdin
	p.enc = json.NewEncoder(stdin)
	p.enc.SetEscapeHTML(false)

	go p.readLoop(outR)
	go p.logLoop(errR)
	go func() {
		err := cmd.Wait()
		_ = outW.Close()
		_ = errW.Close()
		p.markDead(err)
		close(p.done)
	}()

	helloCtx := ctx
	cancel := func() {}
	if _, ok := ctx.Deadline(); !ok {
		helloCtx, cancel = context.WithTimeout(ctx, p.manager.opts.StartTimeout)
	}
	defer cancel()
	var hello protocol.HelloResult
	if err := p.call(helloCtx, protocol.MethodHello, protocol.HelloParams{
		Protocol:    p.manifest.Protocol,
		CoreVersion: p.manager.opts.CoreVersion,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
	}, &hello); err != nil {
		p.stop()
		return fmt.Errorf("plugin %s: handshake: %w", p.manifest.ID, err)
	}
	if hello.PluginID != p.manifest.ID {
		p.stop()
		return fmt.Errorf("plugin %s: handshake id %q", p.manifest.ID, hello.PluginID)
	}
	if hello.PluginVersion != p.manifest.Version {
		p.stop()
		return fmt.Errorf("plugin %s: handshake version %q, manifest %q", p.manifest.ID, hello.PluginVersion, p.manifest.Version)
	}
	if hello.Protocol != p.manifest.Protocol {
		p.stop()
		return fmt.Errorf("plugin %s: handshake protocol %d, manifest %d", p.manifest.ID, hello.Protocol, p.manifest.Protocol)
	}
	p.log("info", "plugin started", "id", p.manifest.ID, "version", p.manifest.Version, "pid", cmd.Process.Pid)
	return nil
}

func (p *process) readLoop(r *io.PipeReader) {
	defer r.Close()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxProtocolLine)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var msg protocol.Message
		if err := json.Unmarshal(line, &msg); err != nil {
			p.log("warn", "invalid plugin message", "id", p.manifest.ID, "err", err.Error())
			continue
		}
		p.dispatch(msg)
	}
	if err := scanner.Err(); err != nil {
		p.markDead(fmt.Errorf("plugin %s: read protocol: %w", p.manifest.ID, err))
	}
}

func (p *process) dispatch(msg protocol.Message) {
	if msg.ID != nil {
		p.mu.Lock()
		ch := p.pending[*msg.ID]
		delete(p.pending, *msg.ID)
		p.mu.Unlock()
		if ch == nil {
			p.log("warn", "response for unknown request", "id", p.manifest.ID, "request", *msg.ID)
			return
		}
		ch <- callResult{msg: msg}
		return
	}
	if msg.Method != "" {
		if msg.Method == protocol.MethodStreamChunk {
			var chunk protocol.StreamChunk
			if err := json.Unmarshal(msg.Params, &chunk); err != nil {
				p.log("warn", "invalid stream chunk", "id", p.manifest.ID, "err", err.Error())
				return
			}
			p.mu.Lock()
			handler := p.streams[chunk.RequestID]
			p.mu.Unlock()
			if handler == nil {
				p.log("warn", "stream chunk for unknown request", "id", p.manifest.ID, "request", chunk.RequestID)
				return
			}
			if err := handler(chunk); err != nil {
				p.log("warn", "stream handler failed", "id", p.manifest.ID, "request", chunk.RequestID, "err", err.Error())
				_ = p.notify(protocol.MethodCancel, protocol.CancelParams{ID: chunk.RequestID})
			}
			return
		}
		if msg.Method == protocol.MethodStreamAck {
			return
		}
		// v1 只处理 stream/cancel 之外的通知；记录后丢弃，保持协议向前兼容。
		p.log("debug", "plugin notification", "id", p.manifest.ID, "method", msg.Method)
		return
	}
	p.log("warn", "plugin message without id or method", "id", p.manifest.ID)
}

func (p *process) logLoop(r *io.PipeReader) {
	defer r.Close()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxLogLine)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			p.log("info", "plugin stderr", "id", p.manifest.ID, "line", line)
		}
	}
}

func (p *process) log(level, msg string, kv ...any) {
	if p.manager != nil && p.manager.opts.Logf != nil {
		p.manager.opts.Logf(level, msg, kv...)
	}
}

func (p *process) call(ctx context.Context, method string, params any, out any) error {
	if p.isDead() {
		return p.deadError()
	}
	id := p.nextID.Add(1)
	req, err := protocol.NewRequest(id, method, params)
	if err != nil {
		return err
	}
	ch := make(chan callResult, 1)
	p.mu.Lock()
	if p.exitErr != nil {
		err := p.exitErr
		p.mu.Unlock()
		return err
	}
	p.pending[id] = ch
	p.mu.Unlock()

	if err := p.write(req); err != nil {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		p.markDead(err)
		return err
	}
	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if res.msg.Error != nil {
			return res.msg.Error
		}
		if out == nil || len(res.msg.Result) == 0 {
			return nil
		}
		return json.Unmarshal(res.msg.Result, out)
	case <-ctx.Done():
		_ = p.notify(protocol.MethodCancel, protocol.CancelParams{ID: id})
		p.deferDeletePending(id)
		return ctx.Err()
	case <-p.dead:
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return p.deadError()
	}
}

// deferDeletePending 在取消后短暂保留 pending，让插件晚到的取消回包正常消费，
// 不把正常取消记成 unknown request；超时仍未回包再清理，避免长期占用。
func (p *process) deferDeletePending(id int64) {
	go func() {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
			p.mu.Lock()
			delete(p.pending, id)
			p.mu.Unlock()
		case <-p.dead:
		}
	}()
}

func (p *process) stream(ctx context.Context, params protocol.StreamParams, onChunk func(protocol.StreamChunk) error) error {
	if p.isDead() {
		return p.deadError()
	}
	id := p.nextID.Add(1)
	req, err := protocol.NewRequest(id, protocol.MethodSessionStream, params)
	if err != nil {
		return err
	}
	ch := make(chan callResult, 1)
	var handlerErr error
	var handlerMu sync.Mutex
	handler := func(chunk protocol.StreamChunk) error {
		handlerMu.Lock()
		failed := handlerErr != nil
		handlerMu.Unlock()
		if failed {
			return nil
		}
		if err := onChunk(chunk); err != nil {
			handlerMu.Lock()
			if handlerErr == nil {
				handlerErr = err
			}
			handlerMu.Unlock()
			return err
		}
		return nil
	}

	p.mu.Lock()
	if p.exitErr != nil {
		err := p.exitErr
		p.mu.Unlock()
		return err
	}
	p.pending[id] = ch
	p.streams[id] = handler
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		delete(p.streams, id)
		p.mu.Unlock()
	}()

	if err := p.write(req); err != nil {
		p.markDead(err)
		return err
	}
	select {
	case res := <-ch:
		handlerMu.Lock()
		hErr := handlerErr
		handlerMu.Unlock()
		if hErr != nil {
			return hErr
		}
		if res.err != nil {
			return res.err
		}
		if res.msg.Error != nil {
			return res.msg.Error
		}
		var result protocol.StreamResult
		if len(res.msg.Result) > 0 {
			if err := json.Unmarshal(res.msg.Result, &result); err != nil {
				return err
			}
		}
		return nil
	case <-ctx.Done():
		deleteStream := func() {
			p.mu.Lock()
			delete(p.pending, id)
			delete(p.streams, id)
			p.mu.Unlock()
		}
		deleteStream()
		_ = p.notify(protocol.MethodCancel, protocol.CancelParams{ID: id})
		handlerMu.Lock()
		hErr := handlerErr
		handlerMu.Unlock()
		if hErr != nil {
			return hErr
		}
		return ctx.Err()
	case <-p.dead:
		return p.deadError()
	}
}

func (p *process) notify(method string, params any) error {
	note, err := protocol.NewNotification(method, params)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.enc == nil {
		return errors.New("plugin: process is not running")
	}
	return p.enc.Encode(note)
}

func (p *process) write(v any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.enc == nil {
		return errors.New("plugin: process is not running")
	}
	return p.enc.Encode(v)
}

func (p *process) markDead(err error) {
	p.deadOnce.Do(func() {
		p.mu.Lock()
		p.exitErr = err
		pending := make([]chan callResult, 0, len(p.pending))
		for id, ch := range p.pending {
			pending = append(pending, ch)
			delete(p.pending, id)
		}
		p.mu.Unlock()
		close(p.dead)
		for _, ch := range pending {
			ch <- callResult{err: p.deadError()}
		}
		if p.manager != nil {
			p.manager.processExited(p)
		}
	})
}

func (p *process) deadError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exitErr != nil {
		return fmt.Errorf("plugin %s: %w", p.manifest.ID, p.exitErr)
	}
	return fmt.Errorf("plugin %s: process exited", p.manifest.ID)
}

func (p *process) isDead() bool {
	select {
	case <-p.dead:
		return true
	default:
		return false
	}
}

// stop 先请求 shutdown，再关 stdin；超时后强杀。可重复调用。
func (p *process) stop() {
	p.stopOnce.Do(func() {
		if p.cmd == nil || p.cmd.Process == nil {
			return
		}
		_ = p.notify(protocol.MethodShutdown, nil)
		if p.stdin != nil {
			_ = p.stdin.Close()
		}
		select {
		case <-p.done:
			return
		case <-time.After(stopTimeout):
		}
		_ = p.cmd.Process.Kill()
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
	})
}

// pluginEnv 只传插件正常启动所需的变量；数据库凭据走协议，不放进环境。
func pluginEnv() []string {
	keys := []string{
		"PATH", "HOME", "USERPROFILE", "TMPDIR", "TMP", "TEMP",
		"SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "COMSPEC", "PATHEXT",
		"APPDATA", "LOCALAPPDATA", "PROGRAMDATA",
		"LANG", "LC_ALL", "LC_CTYPE",
		"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
		"LD_LIBRARY_PATH", "DYLD_LIBRARY_PATH", "DUCKDB_LIBRARY_PATH",
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}
