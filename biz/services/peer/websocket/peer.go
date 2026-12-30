package websocket

import (
	"sync/atomic"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
)

// Peer stores WebTorrent-specific state separately from pointer-free BT peer records.
type Peer struct {
	ID         string
	conn       atomic.Pointer[model.Conn]
	Offers     []*model.Offer
	LastSeen   uint32
	ua         common.UAHandle
	Left       uint64
	Uploaded   uint64
	Downloaded uint64
	Event      common.PeerEvent
}

func (p *Peer) SetUserAgent(ua string) {
	p.ua = common.MakeUA(ua)
}

func (p *Peer) ClearUserAgent() {
	p.ua = common.UAHandle{}
}

func (p *Peer) UserAgent() string {
	return common.UAValue(p.ua)
}

func (p *Peer) GetConn() *model.Conn {
	return p.conn.Load()
}

func (p *Peer) SetConn(c *model.Conn) {
	p.conn.Store(c)
}

func (p *Peer) ClearConn() {
	p.conn.Store(nil)
}

func (p *Peer) ClearConnIf(expected *model.Conn) bool {
	return p.conn.CompareAndSwap(expected, nil)
}
