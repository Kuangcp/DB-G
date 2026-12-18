package mcp

import (
	"context"
	"errors"
	"sync"
	"time"

	"db-g/app"
	"db-g/engine"
)

const (
	maxPoolSessions = 2
	openTimeout     = 5 * time.Second
	idleTimeout     = 5 * time.Minute
	reapInterval    = time.Minute
)

var errPoolClosed = errors.New("mcp: session pool is closed")

type poolEntry struct {
	session  engine.Session
	refs     int
	lastUsed time.Time
}

type sessionPool struct {
	mu      sync.Mutex
	entries map[string]*poolEntry
	sem     chan struct{}
	closed  bool
	stop    chan struct{}
	done    chan struct{}
}

func newSessionPool() *sessionPool {
	p := &sessionPool{
		entries: map[string]*poolEntry{},
		sem:     make(chan struct{}, maxPoolSessions),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	go p.reapLoop()
	return p
}

// acquire 返回一个按连接复用的只读会话。release 必须调用一次。
func (p *sessionPool) acquire(ctx context.Context, prof app.ConnProfile) (engine.Session, func(), error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, nil, errPoolClosed
	}
	if e := p.entries[prof.ID]; e != nil {
		e.refs++
		e.lastUsed = time.Now()
		p.mu.Unlock()
		return e.session, func() { p.release(prof.ID) }, nil
	}
	p.mu.Unlock()

	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-p.stop:
		return nil, nil, errPoolClosed
	}

	// 拿信号量后重新检查：另一个请求可能已经打开了同一连接。
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-p.sem
		return nil, nil, errPoolClosed
	}
	if e := p.entries[prof.ID]; e != nil {
		e.refs++
		e.lastUsed = time.Now()
		p.mu.Unlock()
		<-p.sem
		return e.session, func() { p.release(prof.ID) }, nil
	}
	p.mu.Unlock()

	sess, err := openReadOnly(ctx, prof)
	if err != nil {
		<-p.sem
		return nil, nil, err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = sess.Close()
		<-p.sem
		return nil, nil, errPoolClosed
	}
	if e := p.entries[prof.ID]; e != nil {
		// 第三次检查仍然有竞态窗口；关闭新会话，复用已有会话。
		e.refs++
		e.lastUsed = time.Now()
		p.mu.Unlock()
		_ = sess.Close()
		<-p.sem
		return e.session, func() { p.release(prof.ID) }, nil
	}
	p.entries[prof.ID] = &poolEntry{session: sess, refs: 1, lastUsed: time.Now()}
	p.mu.Unlock()
	return sess, func() { p.release(prof.ID) }, nil
}

func openReadOnly(ctx context.Context, prof app.ConnProfile) (engine.Session, error) {
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	sess, err := engine.Open(app.EngineProfile(prof, true))
	if err != nil {
		return nil, err
	}
	if err := sess.Open(openCtx); err != nil {
		_ = sess.Close()
		return nil, err
	}
	return sess, nil
}

func (p *sessionPool) release(connID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.entries[connID]
	if e == nil {
		return
	}
	if e.refs > 0 {
		e.refs--
	}
	e.lastUsed = time.Now()
}

func (p *sessionPool) reapLoop() {
	defer close(p.done)
	ticker := time.NewTicker(reapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			p.reapIdle()
		case <-p.stop:
			return
		}
	}
}

func (p *sessionPool) reapIdle() {
	now := time.Now()
	var closeNow []engine.Session
	p.mu.Lock()
	for id, e := range p.entries {
		if e.refs == 0 && now.Sub(e.lastUsed) >= idleTimeout {
			delete(p.entries, id)
			closeNow = append(closeNow, e.session)
			select {
			case <-p.sem:
			default:
			}
		}
	}
	p.mu.Unlock()
	for _, sess := range closeNow {
		_ = sess.Close()
	}
}

// forget drops one connection's pooled session; used when the profile changes or is deleted.
func (p *sessionPool) forget(connID string) {
	p.mu.Lock()
	e := p.entries[connID]
	if e != nil {
		delete(p.entries, connID)
	}
	p.mu.Unlock()
	if e != nil {
		_ = e.session.Close()
		select {
		case <-p.sem:
		default:
		}
	}
}

func (p *sessionPool) closeAll() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	close(p.stop)
	entries := p.entries
	p.entries = map[string]*poolEntry{}
	p.mu.Unlock()

	for _, e := range entries {
		_ = e.session.Close()
	}
}

// Close 停止回收协程并关闭全部会话。
func (p *sessionPool) Close() {
	p.closeAll()
	<-p.done
}
