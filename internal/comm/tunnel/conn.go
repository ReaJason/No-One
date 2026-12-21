package tunnel

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/mux"
)

type tunnelAddr struct {
	network string
	addr    string
}

func (a tunnelAddr) Network() string { return a.network }
func (a tunnelAddr) String() string  { return a.addr }

// Conn implements net.Conn plus half-close (CloseWrite / CloseRead) over a NNEP/3.0 mux.Stream.
type Conn struct {
	stream     *mux.Stream
	hopSiteID  string
	routeKey   string
	localAddr  net.Addr
	remoteAddr net.Addr
	bytesIn    *atomic.Int64
	bytesOut   *atomic.Int64
	onClose    func()
	closeOnce  sync.Once
}

var _ net.Conn = (*Conn)(nil)

func (c *Conn) Read(p []byte) (int, error) {
	n, err := c.stream.Read(p)
	if n > 0 && c.bytesIn != nil {
		c.bytesIn.Add(int64(n))
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			return n, io.EOF
		}
		if errors.Is(err, mux.ErrDeadlineExceeded) {
			return n, errTimeout{}
		}
		return n, ErrorFromMuxReset(err)
	}
	return n, nil
}

func (c *Conn) Write(p []byte) (int, error) {
	n, err := c.stream.Write(p)
	if n > 0 && c.bytesOut != nil {
		c.bytesOut.Add(int64(n))
	}
	if err != nil {
		if errors.Is(err, mux.ErrDeadlineExceeded) {
			return n, errTimeout{}
		}
		return n, ErrorFromMuxReset(err)
	}
	return n, nil
}

func (c *Conn) CloseWrite() error {
	return c.stream.CloseWrite()
}

func (c *Conn) CloseRead() error {
	return c.stream.CloseRead()
}

func (c *Conn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.stream.Close()
		if c.onClose != nil {
			c.onClose()
		}
	})
	return err
}

func (c *Conn) Abort(code uint16, msg string) error {
	var err error
	c.closeOnce.Do(func() {
		err = c.stream.AbortLocal(code, msg)
		if c.onClose != nil {
			c.onClose()
		}
	})
	return err
}

func (c *Conn) LocalAddr() net.Addr                { return c.localAddr }
func (c *Conn) RemoteAddr() net.Addr               { return c.remoteAddr }
func (c *Conn) SetDeadline(t time.Time) error      { return c.stream.SetDeadline(t) }
func (c *Conn) SetReadDeadline(t time.Time) error  { return c.stream.SetReadDeadline(t) }
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.stream.SetWriteDeadline(t) }
func (c *Conn) HopSiteID() string                  { return c.hopSiteID }
func (c *Conn) RouteKey() string                   { return c.routeKey }
func (c *Conn) StreamID() uint32                   { return c.stream.ID() }

type errTimeout struct{}

func (errTimeout) Error() string   { return "tunnel: i/o timeout" }
func (errTimeout) Timeout() bool   { return true }
func (errTimeout) Temporary() bool { return true }
