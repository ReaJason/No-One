package dubbo

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const DefaultTimeout = 15 * time.Second

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type ClientConfig struct {
	DialContext  DialFunc
	Timeout      time.Duration
	MaxBodyBytes int
	IdleTimeout  time.Duration
}

type pendingDial struct {
	done       chan struct{}
	connection *clientConnection
	err        error
}

type Client struct {
	dialContext  DialFunc
	timeout      time.Duration
	maxBodyBytes int
	idleTimeout  time.Duration
	closeCtx     context.Context
	closeCancel  context.CancelFunc
	mu           sync.Mutex
	connections  map[string]*clientConnection
	dialing      map[string]*pendingDial
	closed       bool
}

type responseFrame struct {
	flags     byte
	status    byte
	requestID uint64
	body      []byte
	err       error
}

type clientConnection struct {
	client       *Client
	address      string
	conn         net.Conn
	writeMu      sync.Mutex
	mu           sync.Mutex
	pending      map[uint64]chan responseFrame
	closed       atomic.Bool
	closeOnce    sync.Once
	readFinished chan struct{}
	idleTimeout  time.Duration
	idleTimer    *time.Timer
}

func NewClient(config ClientConfig) (*Client, error) {
	if config.DialContext == nil {
		return nil, errors.New("dubbo: dial context is required")
	}
	if config.Timeout <= 0 {
		return nil, errors.New("dubbo: timeout must be positive")
	}
	if config.MaxBodyBytes <= 0 {
		return nil, errors.New("dubbo: max body bytes must be positive")
	}
	if config.IdleTimeout <= 0 {
		return nil, errors.New("dubbo: idle timeout must be positive")
	}
	closeCtx, closeCancel := context.WithCancel(context.Background())
	return &Client{
		dialContext:  config.DialContext,
		timeout:      config.Timeout,
		maxBodyBytes: config.MaxBodyBytes,
		idleTimeout:  config.IdleTimeout,
		closeCtx:     closeCtx,
		closeCancel:  closeCancel,
		connections:  make(map[string]*clientConnection),
		dialing:      make(map[string]*pendingDial),
	}, nil
}

func (c *Client) Call(ctx context.Context, address string, req Request) (Response, error) {
	if c == nil {
		return Response{}, errors.New("dubbo: client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx := ctx
	cancel := func() {}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		opCtx, cancel = context.WithTimeout(ctx, c.timeout)
	}
	defer cancel()

	requestID := nextRequestID()
	frame, err := EncodeRequestFrameWithLimit(requestID, req, c.maxBodyBytes)
	if err != nil {
		return Response{}, err
	}
	for attempt := range 2 {
		conn, reused, err := c.connection(opCtx, address)
		if err != nil {
			return Response{}, err
		}
		responses, err := conn.register(requestID)
		if err != nil {
			conn.close(err)
			if attempt == 0 && reused && opCtx.Err() == nil {
				continue
			}
			return Response{}, classifyContextError(opCtx, err)
		}
		if err = conn.write(opCtx, frame); err != nil {
			conn.remove(requestID)
			conn.close(err)
			if attempt == 0 && reused && opCtx.Err() == nil {
				continue
			}
			return Response{}, classifyContextError(opCtx, err)
		}
		select {
		case <-opCtx.Done():
			conn.remove(requestID)
			return Response{}, opCtx.Err()
		case result := <-responses:
			if result.err != nil {
				if attempt == 0 && reused && opCtx.Err() == nil && isStaleConnectionReadError(result.err) {
					conn.close(result.err)
					continue
				}
				return Response{}, classifyContextError(opCtx, result.err)
			}
			response, decodeErr := DecodeResponseWithFlags(result.flags, result.status, result.body)
			if decodeErr != nil {
				if remoteErr, ok := errors.AsType[*RemoteError](decodeErr); ok {
					return response, remoteErr
				}
				return response, classifyContextError(opCtx, decodeErr)
			}
			return response, nil
		}
	}
	return Response{}, errors.New("dubbo: call retry attempts exhausted")
}

func (c *Client) CallBridge(ctx context.Context, address, group string, req Request) ([]byte, error) {
	if req.Attachments == nil {
		req.Attachments = make(map[string]any)
	}
	if group != "" {
		req.Attachments["group"] = group
	}
	response, err := c.Call(ctx, address, req)
	if err != nil {
		return nil, err
	}
	return readResponseBody(response)
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	connections := make([]*clientConnection, 0, len(c.connections))
	for _, connection := range c.connections {
		connections = append(connections, connection)
	}
	c.connections = make(map[string]*clientConnection)
	c.mu.Unlock()
	if c.closeCancel != nil {
		c.closeCancel()
	}
	for _, connection := range connections {
		connection.close(errors.New("dubbo: client closed"))
	}
	return nil
}

func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	c.mu.Lock()
	connections := make([]*clientConnection, 0, len(c.connections))
	for _, connection := range c.connections {
		connections = append(connections, connection)
	}
	c.mu.Unlock()
	idleErr := errors.New("dubbo: idle connection closed")
	for _, connection := range connections {
		if connection.tryMarkIdleClosing() {
			connection.close(idleErr)
		}
	}
}

func (c *Client) connection(ctx context.Context, address string) (*clientConnection, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	for {
		connection, dial, err := c.findOrStartDial(ctx, address)
		if connection != nil || err != nil {
			return connection, connection != nil, err
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-dial.done:
			if dial.err != nil {
				return nil, false, dial.err
			}
			if dial.connection != nil && !dial.connection.closed.Load() {
				return dial.connection, false, nil
			}
		}
	}
}

func (c *Client) findOrStartDial(ctx context.Context, address string) (*clientConnection, *pendingDial, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, nil, errors.New("dubbo: client closed")
	}
	if existing := c.connections[address]; existing != nil && !existing.closed.Load() {
		c.mu.Unlock()
		return existing, nil, nil
	}
	if existingDial := c.dialing[address]; existingDial != nil {
		c.mu.Unlock()
		return nil, existingDial, nil
	}
	dial := &pendingDial{done: make(chan struct{})}
	c.dialing[address] = dial
	c.mu.Unlock()

	go c.dialConnection(ctx, address, dial)
	return nil, dial, nil
}

func (c *Client) dialConnection(ctx context.Context, address string, dial *pendingDial) {
	dialCtx, dialCancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	defer dialCancel()
	if c.closeCtx != nil {
		stopClose := context.AfterFunc(c.closeCtx, dialCancel)
		defer stopClose()
	}

	raw, err := c.dialContext(dialCtx, "tcp", address)
	if err != nil {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			c.finishDial(address, dial, nil, errors.New("dubbo: client closed"))
			return
		}
		c.finishDial(address, dial, nil, classifyContextError(dialCtx, err))
		return
	}
	connection := &clientConnection{
		client:       c,
		address:      address,
		conn:         raw,
		pending:      make(map[uint64]chan responseFrame),
		readFinished: make(chan struct{}),
		idleTimeout:  c.idleTimeout,
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = raw.Close()
		c.finishDial(address, dial, nil, errors.New("dubbo: client closed"))
		return
	}
	c.connections[address] = connection
	c.mu.Unlock()
	connection.mu.Lock()
	connection.scheduleIdleLocked()
	connection.mu.Unlock()
	go connection.readLoop()
	c.finishDial(address, dial, connection, nil)
}

func (c *Client) finishDial(address string, dial *pendingDial, connection *clientConnection, err error) {
	c.mu.Lock()
	if c.dialing[address] == dial {
		delete(c.dialing, address)
	}
	c.mu.Unlock()
	dial.connection = connection
	dial.err = err
	close(dial.done)
}

func (c *Client) removeConnection(connection *clientConnection) {
	c.mu.Lock()
	if c.connections[connection.address] == connection {
		delete(c.connections, connection.address)
	}
	c.mu.Unlock()
}

func (c *clientConnection) register(requestID uint64) (chan responseFrame, error) {
	response := make(chan responseFrame, 1)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return nil, errors.New("dubbo: connection closed")
	}
	if _, exists := c.pending[requestID]; exists {
		return nil, errors.New("dubbo: duplicate request id")
	}
	c.pending[requestID] = response
	c.stopIdleTimerLocked()
	return response, nil
}

func (c *clientConnection) remove(requestID uint64) {
	c.mu.Lock()
	delete(c.pending, requestID)
	c.scheduleIdleLocked()
	c.mu.Unlock()
}

func (c *clientConnection) tryMarkIdleClosing() bool {
	c.mu.Lock()
	if c.closed.Load() || len(c.pending) > 0 {
		c.mu.Unlock()
		return false
	}
	c.stopIdleTimerLocked()
	c.closed.Store(true)
	c.mu.Unlock()
	return true
}

func (c *clientConnection) stopIdleTimerLocked() {
	if c.idleTimer != nil {
		c.idleTimer.Stop()
		c.idleTimer = nil
	}
}

func (c *clientConnection) scheduleIdleLocked() {
	if c.closed.Load() || len(c.pending) > 0 || c.idleTimeout <= 0 {
		return
	}
	c.stopIdleTimerLocked()
	c.idleTimer = time.AfterFunc(c.idleTimeout, func() {
		if c.tryMarkIdleClosing() {
			c.close(errors.New("dubbo: idle connection closed"))
		}
	})
}

func (c *clientConnection) write(ctx context.Context, frame []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return errors.New("dubbo: connection closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(c.client.timeout)
	}
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		c.close(err)
		return err
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = c.conn.SetWriteDeadline(time.Now())
	})
	err := writeAll(c.conn, frame)
	canceled := !stopCancel()
	_ = c.conn.SetWriteDeadline(time.Time{})
	if err != nil || canceled || ctx.Err() != nil {
		if err == nil {
			err = ctx.Err()
			if err == nil {
				err = context.Canceled
			}
		}
		c.close(err)
		return err
	}
	return nil
}

func (c *clientConnection) readLoop() {
	defer close(c.readFinished)
	for {
		flags, status, requestID, body, err := readFrame(c.conn, c.client.maxBodyBytes)
		if err != nil {
			c.close(classifyContextError(context.Background(), err))
			return
		}
		requestFrame := flags&flagRequest != 0
		eventFrame := flags&flagEvent != 0
		if requestFrame {
			if eventFrame && flags&flagTwoWay != 0 {
				heartbeat := encodeHeartbeatResponse(requestID, flags&serialMask)
				hbCtx, cancel := context.WithTimeout(context.Background(), min(c.client.timeout, 5*time.Second))
				writeErr := c.write(hbCtx, heartbeat)
				cancel()
				if writeErr != nil {
					c.close(writeErr)
					return
				}
			}
			continue
		}
		if eventFrame {
			continue
		}
		c.mu.Lock()
		response := c.pending[requestID]
		delete(c.pending, requestID)
		c.scheduleIdleLocked()
		c.mu.Unlock()
		if response != nil {
			response <- responseFrame{
				flags:     flags,
				status:    status,
				requestID: requestID,
				body:      body,
			}
		}
	}
}

func (c *clientConnection) close(err error) {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		c.mu.Lock()
		c.stopIdleTimerLocked()
		c.mu.Unlock()
		_ = c.conn.Close()
		c.client.removeConnection(c)
		c.mu.Lock()
		pending := c.pending
		c.pending = make(map[uint64]chan responseFrame)
		c.mu.Unlock()
		for _, response := range pending {
			response <- responseFrame{err: err}
		}
	})
}

var fallbackRequestID atomic.Uint64

func nextRequestID() uint64 {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err == nil {
		id := binary.BigEndian.Uint64(raw[:])
		if id != 0 {
			return id
		}
	}
	for {
		id := fallbackRequestID.Add(1)
		if id != 0 {
			return id
		}
	}
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := writer.Write(data)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		data = data[written:]
	}
	return nil
}

func isStaleConnectionReadError(err error) bool {
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE)
}

func classifyContextError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if _, ok := errors.AsType[*ProtocolError](err); ok {
		return err
	}
	if _, ok := errors.AsType[*RemoteError](err); ok {
		return err
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return fmt.Errorf("dubbo network timeout: %w", err)
	}
	return fmt.Errorf("dubbo network error: %w", err)
}
