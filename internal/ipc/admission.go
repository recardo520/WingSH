package ipc

import (
	"net"
	"sync"
	"sync/atomic"
)

// Admission is nonblocking: excess callers get an explicit overload response,
// rather than accumulating goroutines waiting for a permit. Body reservations
// include decoding copies and live until the response has been written.
type admission struct {
	decoders        chan struct{}
	controlDecoders chan struct{}
	cancelDecoders  chan struct{}
	ordinary        chan struct{}
	waiters         chan struct{}
	control         chan struct{}
	cancellations   chan struct{}
	bytes           atomic.Int64
	controlBytes    atomic.Int64
}

func newAdmission() *admission {
	return &admission{decoders: make(chan struct{}, 32), controlDecoders: make(chan struct{}, 8), cancelDecoders: make(chan struct{}, 2), ordinary: make(chan struct{}, 32), waiters: make(chan struct{}, 64), control: make(chan struct{}, 16), cancellations: make(chan struct{}, 8)}
}
func enter(gate chan struct{}) bool {
	select {
	case gate <- struct{}{}:
		return true
	default:
		return false
	}
}
func (a *admission) reserve(n int64) bool { return reserveBytes(&a.bytes, n, 64<<20) }
func reserveBytes(budget *atomic.Int64, n, limit int64) bool {
	for {
		used := budget.Load()
		if n > limit-used {
			return false
		}
		if budget.CompareAndSwap(used, used+n) {
			return true
		}
	}
}
func (a *admission) gate(method string) chan struct{} {
	switch method {
	case "jobs.cancel", "terminals.close", "terminals.cancel_attach", "connections.cancel_request":
		return a.cancellations
	case "status", "jobs.status", "connections.status":
		return a.control
	case "jobs.wait", "connections.wait", "terminals.read":
		return a.waiters
	default:
		return a.ordinary
	}
}

type boundedListener struct {
	net.Listener
	slots chan struct{}
}

func (l *boundedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if enter(l.slots) {
			verify, closePeer, peerErr := identifyPeer(conn)
			if peerErr != nil {
				verify = func() (string, error) { return "", peerErr }
			}
			return &admittedConn{Conn: conn, directory: verify, closePeer: closePeer, release: func() { <-l.slots }}, nil
		}
		conn.Close()
	}
}

type admittedConn struct {
	net.Conn
	once      sync.Once
	release   func()
	directory func() (string, error)
	closePeer func()
}

func (c *admittedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		if c.closePeer != nil {
			c.closePeer()
		}
		c.release()
	})
	return err
}
