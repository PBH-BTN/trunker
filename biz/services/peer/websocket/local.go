package websocket

import (
	"context"
	"errors"
	"math"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/biz/services/producer"
	"github.com/PBH-BTN/trunker/service/cache"
	"github.com/PBH-BTN/trunker/utils/collections/mapx"
	"github.com/bytedance/gg/gcond"
	"github.com/bytedance/gopkg/util/gopool"
	json "github.com/bytedance/sonic"
	"github.com/xxjwxc/gowp/workpool"
)

type manager struct {
	infoHashMap mapx.SyncStringMap[*infoHashRoot]
}

func newManager() *manager {
	return &manager{
		infoHashMap: mapx.NewSkipMap[*infoHashRoot](),
	}
}

type infoHashRoot struct {
	infoHash string
	peerMap  sync.Map
}

type peerState struct {
	peer atomic.Pointer[common.Peer]
	refs atomic.Int64
	tail atomic.Pointer[peerTurn]
}

type peerTurn struct {
	previous *peerTurn
	done chan struct{}
	sequence uint64
}

var retiredPeer = &common.Peer{Event: common.PeerEvent_Stopped}

func (r *infoHashRoot) acquirePeerState(key string, create, reserve bool) (*peerState, *peerTurn, func(), func(), func()) {
	for {
		value, ok := r.peerMap.Load(key)
		if !ok {
			if !create {
				return nil, nil, nil, nil, nil
			}
			value, _ = r.peerMap.LoadOrStore(key, &peerState{})
		}
		state := value.(*peerState)
		for {
			refs := state.refs.Load()
			if refs < 0 {
				break
			}
			if !state.refs.CompareAndSwap(refs, refs+1) {
				continue
			}
			current, exists := r.peerMap.Load(key)
			if !exists || current != state {
				state.refs.Add(-1)
				break
			}
			var turn *peerTurn
			var wait, finish func()
			if reserve {
				turn, wait, finish = reservePeerState(state)
			}
			release := func() {
				if state.refs.Add(-1) == 0 && state.peer.Load() == retiredPeer {
					if state.refs.CompareAndSwap(0, -1) {
						if state.peer.Load() == retiredPeer {
							r.peerMap.CompareAndDelete(key, state)
						} else {
							state.refs.Store(0)
						}
					}
				}
			}
			return state, turn, wait, finish, release
		}
	}
}

// reservePeerState serializes updates in reservation order without retaining a
// separate queue entry after the peer state is retired.
func reservePeerState(state *peerState) (*peerTurn, func(), func()) {
	turn := &peerTurn{done: make(chan struct{})}
	for {
		previous := state.tail.Load()
		turn.previous = previous
		if state.tail.CompareAndSwap(previous, turn) {
			break
		}
	}

	wait := func() {
		previous := turn.previous
		if previous == nil {
			turn.sequence = 1
		} else {
			<-previous.done
			turn.sequence = previous.sequence + 1
		}
		turn.previous = nil
	}
	finish := func() { close(turn.done) }
	return turn, wait, finish
}


func (r *infoHashRoot) removePeer(key string, conn *model.Conn, checkConn bool) bool {
	state, _, wait, finish, release := r.acquirePeerState(key, false, true)
	if state == nil {
		return false
	}
	defer release()
	wait()
	defer finish()
	for {
		current := state.peer.Load()
		if current == nil || current == retiredPeer {
			return false
		}
		if checkConn && current.Conn != conn {
			return false
		}
		if state.peer.CompareAndSwap(current, retiredPeer) {
			return true
		}
	}
}

func (r *infoHashRoot) rangePeers(f func(string, *common.Peer) bool) {
	r.peerMap.Range(func(key, value any) bool {
		peer := value.(*peerState).peer.Load()
		if peer == nil || peer == retiredPeer {
			return true
		}
		return f(key.(string), peer)
	})
}

// updateKnownPeer builds a complete immutable snapshot from the latest announce.
func updateKnownPeer(knownPeer, announced *common.Peer) (*common.Peer, bool) {
	if knownPeer.Sequence > announced.Sequence {
		return knownPeer, false
	}
	changed := (knownPeer.Left != 0 && announced.Left == 0) || (announced.Event != common.PeerEvent_Unknown && knownPeer.Event != announced.Event)
	updated := *announced
	updated.PreserveSeederStatus(knownPeer)
	updated.Sequence = announced.Sequence
	return &updated, changed
}

func (m *manager) HandleAnnouncePeer(ctx context.Context, req *model.AnnounceRequest) ([]*common.Peer, error) {
	peer := &common.Peer{
		ID:         req.PeerID,
		IP:         net.ParseIP(req.IP),
		IPv4:       net.ParseIP(req.IPv4),
		IPv6:       net.ParseIP(req.IPv6),
		ClientIP:   req.ClientIP,
		Uploaded:   gcond.If(req.Uploaded >= 0, uint64(req.Uploaded), 0),
		Left:       gcond.If(req.LeftOr(-1) >= 0, uint64(req.LeftOr(-1)), math.MaxUint64),
		LeftPresent: req.LeftOr(-1) >= 0,
		Port:       req.Port,
		Type:       req.Type,
		Downloaded: gcond.If(req.Downloaded >= 0, uint64(req.Downloaded), 0),
		Offers:     req.Offers,
		LastSeen:   time.Now(),
		Event:      common.ParsePeerEvent(req.Event),
		UserAgent:  req.UserAgent,
		Conn:       req.Conn,
		Source:     req.Source,
	}
	if peer.IPv4 != nil && peer.IPv4.To4() == nil {
		return nil, errors.New("invalid address")
	}
	if peer.IPv6 != nil && peer.IPv6.To4() != nil {
		return nil, errors.New("invalid address")
	}

	if peer.Event == common.PeerEvent_Stopped {
		if root, ok := m.infoHashMap.Load(req.InfoHash); ok {
					root.removePeer(peer.GetKey(), peer.Conn, peer.Conn != nil)
		}
		if peer.Conn != nil {
			_ = peer.Conn.Close()
		}
		return nil, nil
	}

	root, _ := m.infoHashMap.LoadOrStoreLazy(req.InfoHash, func() *infoHashRoot {
		return &infoHashRoot{
			infoHash: req.InfoHash,
			peerMap:  sync.Map{},
		}
	})
	// Pin the peer state while this announce is in flight. Reserve its sequence
	// before publishing so older requests cannot pass a newer stop or announce.
	state, turn, wait, finish, release := root.acquirePeerState(peer.GetKey(), true, true)
	defer release()
	wait()
	defer finish()
	peer.Sequence = turn.sequence
	if peer.Conn != nil {
		conn := peer.Conn
		peer.Conn.SetCloseCallback(req.InfoHash, func() { root.removePeer(req.PeerID, conn, true) })
	}
	var inserted, changed bool
	var acceptedPeer *common.Peer
	for {
		knownPeer := state.peer.Load()
		if knownPeer != nil && knownPeer != retiredPeer && knownPeer.Sequence > turn.sequence {
			return nil, nil
		}
		if knownPeer == nil || knownPeer == retiredPeer {
			if state.peer.CompareAndSwap(knownPeer, peer) {
				inserted = true
				acceptedPeer = peer
				break
			}
			continue
		}
		updated, stateChanged := updateKnownPeer(knownPeer, peer)
		if updated == knownPeer {
			// A rejected stale announce must not receive offer destinations.
			return nil, nil
		}
		if state.peer.CompareAndSwap(knownPeer, updated) {
			changed = stateChanged
			acceptedPeer = updated
			break
		}
	}
	if inserted || changed {
		gopool.CtxGo(ctx, func() { producer.SendPeerEvent(ctx, req.InfoHash, peer) })
	}
	// get return
	// Use a bounded capacity hint; rangePeers already enforces NumWant.
	resp := make([]*common.Peer, 0, max(0, min(req.NumWant, 64)))
	root.rangePeers(func(_ string, value *common.Peer) bool {
		if value.Type != peer.Type { // same type peer only
			return true
		}
		if value.Type == model.PeerTypeWebtorrent {
			if value.Conn == nil {
				return true
			}
		}
		if value.Event == common.PeerEvent_Stopped { // stopped peer should not return
			return true
		}
		if value.ID == peer.ID {
			return true
		}
		if peer.Type == model.PeerTypeWebtorrent && !common.CanReceiveOffersFrom(acceptedPeer, value) {
			return true
		}

		if len(resp) >= req.NumWant {
			return false
		}
		resp = append(resp, value)
		return true
	})

	return resp, nil
}

func (m *manager) Scrape(ctx context.Context, infoHash string) (*model.ScrapeFile, error) {
	if config.AppConfig.Cache.Enable {
		if v, ok := cache.Get[model.ScrapeFile](ctx, "scrape_ws_"+infoHash); ok {
			return v, nil
		}
	}
	root, ok := m.infoHashMap.Load(infoHash)
	if !ok {
		return &model.ScrapeFile{
			Complete:   0,
			Incomplete: 0,
			Downloaded: 0,
			Seeder:     0,
		}, nil
	}
	var complete, incomplete, downloaded, seeder atomic.Int64
	p := workpool.New(runtime.NumCPU() * 2)
	root.rangePeers(func(_ string, value *common.Peer) bool {
		p.Do(func() error {
			if value.IsSeeder() {
				complete.Add(1)
				// left == 0 means the peer has downloaded the full torrent.
				if value.Left == 0 {
					downloaded.Add(1)
				}
				seeder.Add(1)
			} else {
				incomplete.Add(1)
			}
			return nil
		})
		return true
	})

	_ = p.Wait()
	ret := &model.ScrapeFile{
		Seeder:     int(seeder.Load()),
		Complete:   int(complete.Load()),
		Incomplete: int(incomplete.Load()),
		Downloaded: int(downloaded.Load()), // 这个目前不实现
	}
	if config.AppConfig.Cache.Enable {
		_ = cache.Set(ctx, "scrape_ws_"+infoHash, ret, time.Minute*5)
	}
	return ret, nil
}

func (m *manager) AnswerToPeer(ctx context.Context, infoHash string, peerID string, answerBody []byte) error {
	root, ok := m.infoHashMap.Load(infoHash)
	if !ok {
		return errors.New("info hash not found")
	}
	value, ok := root.peerMap.Load(peerID)
	if !ok {
		return errors.New("peer not found")
	}
	peer := value.(*peerState).peer.Load()
	if peer == nil || peer == retiredPeer {
		return errors.New("peer not found")
	}
	if peer.Conn == nil {
		return errors.New("peer not connected")
	}
	resp := map[string]any{}
	_ = json.Unmarshal(answerBody, &resp)
	delete(resp, "to_peer_id")
	err := peer.Conn.WriteJSON(resp)
	if err != nil {
		if strings.Contains(err.Error(), "close") {
			return errors.New("remote peer offline")
		}
		return err
	}
	return nil
}
