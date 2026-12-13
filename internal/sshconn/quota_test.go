package sshconn

import (
	"context"
	"sync"
	"testing"
	"time"
)

func waitQueue(t *testing.T, p *channelPool, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		n := len(p.waiting)
		p.mu.Unlock()
		if n == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("queue did not reach expected size")
}
func TestChannelBudgetFIFOResizeAndCancellation(t *testing.T) {
	p := &channelPool{budget: 2}
	closed := make(chan struct{})
	first, err := p.acquire(context.Background(), closed)
	if err != nil {
		t.Fatal(err)
	}
	control, err := p.acquireControl(context.Background(), closed)
	if err != nil {
		t.Fatal(err)
	}
	defer control()
	order := make(chan int, 3)
	releases := make(chan func(), 3)
	var workers sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	for i := range 3 {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			c := context.Background()
			if i == 1 {
				c = ctx
			}
			release, err := p.acquire(c, closed)
			if err != nil {
				if i != 1 {
					t.Error(err)
				}
				return
			}
			order <- i
			releases <- release
		}(i)
		waitQueue(t, p, i+1)
	}
	cancel()
	waitQueue(t, p, 2)
	first()
	select {
	case n := <-order:
		if n != 0 {
			t.Fatalf("first=%d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("first blocked")
	}
	r0 := <-releases
	if err := p.resize(3); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-order:
		if n != 2 {
			t.Fatalf("second=%d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("resize failed to dispatch")
	}
	r2 := <-releases
	if err := p.resize(2); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	if _, err := p.acquire(ctx2, closed); err == nil {
		t.Fatal("shrinking granted beyond budget")
	}
	r0()
	r2()
	workers.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ordinary != 0 || len(p.waiting) != 0 {
		t.Fatalf("leaked quota: %+v", p)
	}
}

func TestControlChannelAvailableWhenDataBudgetFull(t *testing.T) {
	p := &channelPool{budget: 2}
	closed := make(chan struct{})
	ordinary, err := p.acquire(context.Background(), closed)
	if err != nil {
		t.Fatal(err)
	}
	defer ordinary()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	control, err := p.acquireControl(ctx, closed)
	if err != nil {
		t.Fatal("control queued behind full budget", err)
	}
	wait, stop := context.WithCancel(context.Background())
	stop()
	if _, err := p.acquireControl(wait, closed); err == nil {
		t.Fatal("multiple control slots granted")
	}
	control()
	control, err = p.acquireControl(ctx, closed)
	if err != nil {
		t.Fatal(err)
	}
	control()
}
