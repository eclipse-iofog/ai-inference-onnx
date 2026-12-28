package grpcapi

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
)

// trackedConn counts the bytes of one connection, so a call can tell a slow caller from a silent one.
type trackedConn struct {
	net.Conn
	owner *trackedListener
	read  atomic.Int64
	wrote atomic.Int64
	// closed is set when this server or the caller closed the connection.
	closed atomic.Bool

	mu sync.Mutex
	// limit is the write deadline that gRPC or TLS set. It is zero when there is none.
	limit time.Time
	// called is set once a call arrived on the connection.
	called atomic.Bool
}

// Read counts the bytes it returns.
func (c *trackedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// SetDeadline sets the time at which reads and writes fail.
func (c *trackedConn) SetDeadline(t time.Time) error {
	c.setLimit(t)
	return c.Conn.SetDeadline(t)
}

// SetWriteDeadline sets the time at which writes fail.
func (c *trackedConn) SetWriteDeadline(t time.Time) error {
	c.setLimit(t)
	return c.Conn.SetWriteDeadline(t)
}

func (c *trackedConn) setLimit(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limit = t
}

// Write counts the bytes it writes. It closes the connection when a write stays blocked for writeWait,
// because gRPC notices a failed write only when it reads.
func (c *trackedConn) Write(p []byte) (int, error) {
	deadline := time.Now().Add(c.owner.writeWait)
	c.mu.Lock()
	if !c.limit.IsZero() && c.limit.Before(deadline) {
		deadline = c.limit
	}
	c.mu.Unlock()
	_ = c.Conn.SetWriteDeadline(deadline)
	n, err := c.Conn.Write(p)
	c.wrote.Add(int64(n))
	if err != nil && !c.closed.Load() {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			c.owner.late()
		}
		_ = c.Close()
	}
	return n, err
}

// Close closes the connection and forgets it.
func (c *trackedConn) Close() error {
	c.closed.Store(true)
	c.owner.mu.Lock()
	delete(c.owner.conns, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

// trackedListener hands out tracked connections.
type trackedListener struct {
	net.Listener
	// writeWait is how long one write may take.
	writeWait time.Duration
	// late is called before a connection is closed because its caller did not read.
	late func()

	mu    sync.Mutex
	conns map[*trackedConn]struct{}
}

func trackListener(lis net.Listener, writeWait time.Duration, late func()) *trackedListener {
	return &trackedListener{Listener: lis, writeWait: writeWait, late: late, conns: map[*trackedConn]struct{}{}}
}

// Accept returns the next connection.
func (l *trackedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tracked := &trackedConn{Conn: conn, owner: l}
	l.mu.Lock()
	l.conns[tracked] = struct{}{}
	l.mu.Unlock()
	return tracked, nil
}

// closeUnused closes the connections on which no call has arrived.
// gRPC does not start to shut down while one of them is still in its handshake.
func (l *trackedListener) closeUnused() {
	l.mu.Lock()
	var unused []*trackedConn
	for conn := range l.conns {
		if !conn.called.Load() {
			unused = append(unused, conn)
		}
	}
	l.mu.Unlock()
	for _, conn := range unused {
		_ = conn.Close()
	}
}

// trackedCredentials make the tracked connection of a call available in its context.
type trackedCredentials struct {
	credentials.TransportCredentials
}

type trackedInfo struct {
	credentials.AuthInfo
	conn *trackedConn
}

// ServerHandshake runs the handshake and adds the connection to its result.
func (c trackedCredentials) ServerHandshake(raw net.Conn) (net.Conn, credentials.AuthInfo, error) {
	conn, info, err := c.TransportCredentials.ServerHandshake(raw)
	if err != nil {
		return nil, nil, err
	}
	if tracked, ok := raw.(*trackedConn); ok {
		info = trackedInfo{AuthInfo: info, conn: tracked}
	}
	return conn, info, nil
}

// Clone returns a copy.
func (c trackedCredentials) Clone() credentials.TransportCredentials {
	return trackedCredentials{c.TransportCredentials.Clone()}
}

// connOf returns the connection of the call in ctx, or nil when it is not tracked.
func connOf(ctx context.Context) *trackedConn {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return nil
	}
	info, ok := p.AuthInfo.(trackedInfo)
	if !ok {
		return nil
	}
	return info.conn
}

// received returns the bytes that have arrived on the connection. A nil connection has none.
func (c *trackedConn) received() int64 {
	if c == nil {
		return 0
	}
	return c.read.Load()
}

// sent returns the bytes that were written to the connection. A nil connection has none.
func (c *trackedConn) sent() int64 {
	if c == nil {
		return 0
	}
	return c.wrote.Load()
}
