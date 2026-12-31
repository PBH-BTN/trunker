package model

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bytedance/sonic"
	"github.com/hertz-contrib/websocket"
)

// ConnCallbackKey uniquely identifies a peer membership bound to a Conn.
type ConnCallbackKey struct {
	InfoHash string
	PeerID   string
}

type Conn struct {
	conn           *websocket.Conn
	m              *sync.Mutex
	cbMu           sync.Mutex
	closeCallbacks map[ConnCallbackKey]func()
	closed         *atomic.Bool
}

func NewConn(conn *websocket.Conn) *Conn {
	closed := &atomic.Bool{}
	closed.Store(false)
	return &Conn{
		conn:   conn,
		m:      &sync.Mutex{},
		closed: closed,
	}
}

func (c *Conn) IsClosed() bool {
	return c.closed.Load()
}

// RegisterCloseCallback records cb under cbMu if c has not been closed yet.
// cbMu is a strict leaf lock and must never invoke callbacks or acquire other locks.
func (c *Conn) RegisterCloseCallback(key ConnCallbackKey, cb func()) bool {
	c.cbMu.Lock()
	if c.closed.Load() {
		c.cbMu.Unlock()
		return false
	}
	if c.closeCallbacks == nil {
		c.closeCallbacks = make(map[ConnCallbackKey]func(), 1)
	}
	c.closeCallbacks[key] = cb
	c.cbMu.Unlock()
	return true
}

func (c *Conn) UnregisterCloseCallback(key ConnCallbackKey) {
	c.cbMu.Lock()
	delete(c.closeCallbacks, key)
	c.cbMu.Unlock()
}

func (c *Conn) WriteJSON(v any) error {
	if c.closed.Load() {
		return nil
	}
	payload, err := sonic.Marshal(v)
	if err != nil {
		return err
	}
	c.m.Lock()
	defer c.m.Unlock()
	if c.closed.Load() || c.conn == nil {
		return nil
	}
	err = c.conn.WriteMessage(websocket.TextMessage, payload)
	if err != nil {
		if strings.Contains(err.Error(), "connection has been closed") || strings.Contains(err.Error(), "broken pipe") { // closed is not considered as an error
			return nil
		}
		return err
	}
	return nil
}

func (c *Conn) WriteString(s []byte) error {
	if c.closed.Load() {
		return nil
	}
	c.m.Lock()
	defer c.m.Unlock()
	if c.closed.Load() || c.conn == nil {
		return nil
	}
	return c.conn.WriteMessage(websocket.TextMessage, s)
}

func (c *Conn) closeUnderlying() error {
	c.m.Lock()
	defer c.m.Unlock()
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// CloseIfUnused closes the connection only when no active swarm memberships remain.
func (c *Conn) CloseIfUnused() error {
	c.cbMu.Lock()
	if c.closed.Load() || len(c.closeCallbacks) > 0 {
		c.cbMu.Unlock()
		return nil
	}
	if c.closed.Swap(true) {
		c.cbMu.Unlock()
		return nil
	}
	c.closeCallbacks = nil
	c.cbMu.Unlock()
	return c.closeUnderlying()
}

func (c *Conn) Close() error {
	c.cbMu.Lock()
	if c.closed.Swap(true) {
		c.cbMu.Unlock()
		return nil
	}
	callbacks := c.closeCallbacks
	c.closeCallbacks = nil
	c.cbMu.Unlock()

	for _, cb := range callbacks {
		if cb != nil {
			cb()
		}
	}
	return c.closeUnderlying()
}
