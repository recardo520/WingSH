package sshconn

import (
	"context"
	"sync"
	"time"

	"wingsh/internal/protocol"
)

type channelWaiter struct {
	ready   chan struct{}
	granted bool
}

// One pool owns all session channels. Ordinary requests are FIFO, while one
// reserved control slot stays available for systemd/metadata supervision.
type channelPool struct {
	control          chan struct{}
	mu               sync.Mutex
	budget, ordinary int
	waiting          []*channelWaiter
}

func (p *channelPool) acquireControl(ctx context.Context, closed <-chan struct{}) (func(), error) {
	p.mu.Lock()
	if p.control == nil {
		p.control = make(chan struct{}, 1)
	}
	gate := p.control
	p.mu.Unlock()
	select {
	case gate <- struct{}{}:
		p.mu.Lock()
		if p.ordinary >= p.budget {
			p.mu.Unlock()
			<-gate
			return nil, protocol.Fail("RESOURCE_BUSY", "控制保留通道不可用")
		}
		p.mu.Unlock()
		var once sync.Once
		return func() { once.Do(func() { <-gate }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-closed:
		return nil, protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 已断开")
	}
}

func (p *channelPool) resize(budget int) error {
	if budget < 2 || budget > 64 {
		return protocol.Fail("INVALID_ARGUMENT", "通道预算必须为 2–64")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.budget = budget
	p.dispatch()
	return nil
}

func (p *channelPool) dispatch() {
	for len(p.waiting) > 0 && p.ordinary < p.budget-1 {
		w := p.waiting[0]
		p.waiting[0] = nil
		p.waiting = p.waiting[1:]
		p.ordinary++
		w.granted = true
		close(w.ready)
	}
}

func (p *channelPool) acquire(ctx context.Context, closed <-chan struct{}) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	if len(p.waiting) >= 20 {
		p.mu.Unlock()
		return nil, protocol.Fail("QUOTA_EXCEEDED", "SSH 通道等待队列已满")
	}
	w := &channelWaiter{ready: make(chan struct{})}
	p.waiting = append(p.waiting, w)
	p.dispatch()
	p.mu.Unlock()
	var err error
	select {
	case <-w.ready:
		return p.release(), nil
	case <-ctx.Done():
		err = ctx.Err()
		if err == context.DeadlineExceeded {
			err = protocol.Fail("CHANNEL_QUEUE_TIMEOUT", "等待 SSH 通道超时")
		}
	case <-closed:
		err = protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 已断开")
	}
	p.mu.Lock()
	if w.granted {
		p.ordinary--
	} else {
		for i, queued := range p.waiting {
			if queued == w {
				p.waiting = append(p.waiting[:i], p.waiting[i+1:]...)
				break
			}
		}
	}
	p.dispatch()
	p.mu.Unlock()
	return nil, err
}

func (p *channelPool) release() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.ordinary--
			p.dispatch()
		})
	}
}

func (c *Connection) channelPool() *channelPool {
	c.poolMu.Lock()
	defer c.poolMu.Unlock()
	if c.pool == nil {
		budget := c.Host.ChannelBudget
		if budget == 0 {
			budget = 6
		}
		c.pool = &channelPool{budget: budget}
	}
	return c.pool
}

func (c *Connection) SetChannelBudget(budget int) error { return c.channelPool().resize(budget) }

func (c *Connection) ChannelBudget() int {
	p := c.channelPool()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.budget
}
