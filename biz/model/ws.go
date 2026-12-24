package model

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hertz-contrib/websocket"
)

type Conn struct {
	conn          *websocket.Conn
	m             *sync.Mutex
	CloseCallback func()
	closeCallbacks map[string]func()
	closed        *atomic.Bool
}

func NewConn(conn *websocket.Conn) *Conn {
	closed := &atomic.Bool{}
	closed.Store(false)
	return &Conn{
		conn:    conn,
		m:       &sync.Mutex{},
		closed:  closed,
	}
}

func (c *Conn) WriteJSON(v any) error {
	if c.closed.Load() {
		return nil
	}
	c.m.Lock()
	defer c.m.Unlock()
	err := c.conn.WriteJSON(v)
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
	return c.conn.WriteMessage(websocket.TextMessage, s)
}

// SetCloseCallback registers one cleanup callback per info hash. Repeated
// announces for the same info hash replace that entry without growing the map.
func (c *Conn) SetCloseCallback(infoHash string, callback func()) {
	c.m.Lock()
	if c.closed.Load() {
		c.m.Unlock()
		callback()
		return
	}
	if c.closeCallbacks == nil {
		c.closeCallbacks = make(map[string]func())
	}
	c.closeCallbacks[infoHash] = callback
	c.m.Unlock()
}

func (c *Conn) Close() error {
	c.m.Lock()
	if c.closed.Load() {
		c.m.Unlock()
		return nil
	}
	c.closed.Store(true)
	callbacks := c.closeCallbacks
	c.closeCallbacks = nil
	legacyCallback := c.CloseCallback
	c.m.Unlock()

	if legacyCallback != nil {
		legacyCallback()
	}
	for _, callback := range callbacks {
		callback()
	}
	return c.conn.Close()
}
