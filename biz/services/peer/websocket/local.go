package websocket

import (
	"context"
	stdjson "encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/utils"
	"github.com/bytedance/gg/gcond"
	json "github.com/bytedance/sonic"
)

type manager struct {
	mu          sync.RWMutex
	infoHashMap map[string]*infoHashRoot
}

func newManager() *manager {
	return &manager{
		infoHashMap: make(map[string]*infoHashRoot),
	}
}

func (m *manager) getRoot(ih string) (*infoHashRoot, bool) {
	m.mu.RLock()
	root, ok := m.infoHashMap[ih]
	m.mu.RUnlock()
	return root, ok
}

func (m *manager) getOrCreateRoot(ih string) (*infoHashRoot, bool) {
	m.mu.RLock()
	root, ok := m.infoHashMap[ih]
	m.mu.RUnlock()
	if ok {
		return root, true
	}

	m.mu.Lock()
	root, ok = m.infoHashMap[ih]
	if !ok {
		root = &infoHashRoot{
			infoHash:  ih,
			peers:     make(map[string]*Peer),
			lastClean: time.Now().Unix(),
		}
		m.infoHashMap[ih] = root
	}
	m.mu.Unlock()
	return root, ok
}

func (m *manager) deleteIfEmpty(ih string, target *infoHashRoot) {
	m.mu.Lock()
	r, ok := m.infoHashMap[ih]
	if ok && r == target {
		r.mu.Lock()
		if len(r.peers) == 0 {
			r.deleted = true
			delete(m.infoHashMap, ih)
		}
		r.mu.Unlock()
	}
	m.mu.Unlock()
}

type infoHashRoot struct {
	mu        sync.Mutex
	infoHash  string
	peers     map[string]*Peer
	scrape    common.ScrapeCounter
	lastClean int64
	deleted   bool
}

func (r *infoHashRoot) loadOrStore(key string, peer *Peer) (*Peer, bool) {
	r.mu.Lock()
	if existing, ok := r.peers[key]; ok {
		r.mu.Unlock()
		return existing, true
	}
	r.peers[key] = peer
	r.scrape.Add(peer.Left, peer.Event)
	r.mu.Unlock()
	return peer, false
}

func (r *infoHashRoot) loadAndDelete(key string) (*Peer, bool) {
	r.mu.Lock()
	v, loaded := r.peers[key]
	if loaded {
		delete(r.peers, key)
		r.scrape.Remove(v.Left, v.Event)
	}
	r.mu.Unlock()
	return v, loaded
}

// wsExpiryGraceSeconds covers the +100s announce interval jitter advertised in
// biz/handler/webtorrent.go plus a small network leeway.
const wsExpiryGraceSeconds int64 = 120

func (r *infoHashRoot) loadAndDeleteIfConn(key string, expected *model.Conn) (*Peer, bool) {
	r.mu.Lock()
	v, loaded := r.peers[key]
	if !loaded || v.GetConn() != expected {
		r.mu.Unlock()
		return nil, false
	}
	delete(r.peers, key)
	r.scrape.Remove(v.Left, v.Event)
	r.mu.Unlock()
	return v, true
}

func (r *infoHashRoot) delete(key string) bool {
	_, ok := r.loadAndDelete(key)
	return ok
}

func (m *manager) HandleAnnouncePeer(_ context.Context, req *model.AnnounceRequest) ([]*Peer, error) {
	if err := common.ValidateOptionalIPs(req.IPv4, req.IPv6); err != nil {
		return nil, err
	}

	peer := &Peer{
		ID:         req.PeerID,
		Uploaded:   gcond.If(req.Uploaded >= 0, uint64(req.Uploaded), 0),
		Left:       gcond.If(req.Left >= 0, uint64(req.Left), math.MaxUint64),
		Downloaded: gcond.If(req.Downloaded >= 0, uint64(req.Downloaded), 0),
		Offers:     req.Offers,
		LastSeen:   uint32(time.Now().Unix()),
		Event:      req.ResolvedEvent(),
	}
	if !common.DisableSaveUA() && req.UserAgent != "" {
		peer.SetUserAgent(req.UserAgent)
	}
	peer.SetConn(req.Conn)

	cbKey := model.ConnCallbackKey{
		InfoHash: req.InfoHash,
		PeerID:   req.PeerID,
	}

	if peer.Event == common.PeerEvent_Stopped { // stopped peer must remove and return nothing without creating ghost roots
		if root, ok := m.getRoot(req.InfoHash); ok {
			if removed, deleted := root.loadAndDelete(peer.ID); deleted {
				if oldConn := removed.GetConn(); oldConn != nil {
					oldConn.UnregisterCloseCallback(cbKey)
					removed.ClearConnIf(oldConn)
				}
			}
			m.deleteIfEmpty(req.InfoHash, root)
		}
		if req.Conn != nil {
			req.Conn.UnregisterCloseCallback(cbKey)
			_ = req.Conn.CloseIfUnused()
		}
		return nil, nil
	}

	if req.Conn != nil && req.Conn.IsClosed() {
		return nil, nil
	}

	var root *infoHashRoot
	var existed bool
	for {
		root, existed = m.getOrCreateRoot(req.InfoHash)
		root.mu.Lock()
		if !root.deleted {
			break
		}
		root.mu.Unlock()
	}

	if req.Conn != nil {
		infoHash := req.InfoHash
		peerID := req.PeerID
		target := root
		closingConn := req.Conn
		// Register callback under root.mu via Conn's leaf cbMu before exposing conn to Clean().
		registered := req.Conn.RegisterCloseCallback(cbKey, func() {
			if v, ok := target.loadAndDeleteIfConn(peerID, closingConn); ok {
				v.ClearConnIf(closingConn)
				m.deleteIfEmpty(infoHash, target)
			}
		})
		if !registered {
			root.mu.Unlock()
			m.deleteIfEmpty(req.InfoHash, root)
			return nil, nil
		}
	}

	if knownPeer, ok := root.peers[peer.ID]; ok {
		oldLeft, oldEvent := knownPeer.Left, knownPeer.Event
		knownPeer.Uploaded = peer.Uploaded
		knownPeer.Downloaded = peer.Downloaded
		knownPeer.LastSeen = peer.LastSeen
		knownPeer.Event = peer.Event
		knownPeer.Left = peer.Left
		knownPeer.Offers = peer.Offers
		if common.DisableSaveUA() {
			knownPeer.ClearUserAgent()
		} else if peer.ua != (common.UAHandle{}) {
			knownPeer.ua = peer.ua
		}
		if req.Conn != nil {
			oldConn := knownPeer.GetConn()
			knownPeer.SetConn(req.Conn)
			if oldConn != nil && oldConn != req.Conn {
				oldConn.UnregisterCloseCallback(cbKey)
			}
		}
		root.scrape.Update(oldLeft, oldEvent, peer.Left, peer.Event)
	} else {
		root.peers[peer.ID] = peer
		root.scrape.Add(peer.Left, peer.Event)
	}

	if !existed && len(root.peers) == 1 { // first seen torrent
		root.mu.Unlock()
		return nil, nil
	}

	resp := make([]*Peer, 0, utils.Positive(min(len(root.peers), req.NumWant)))
	for _, value := range root.peers {
		if value.GetConn() == nil {
			continue
		}
		if value.Event == common.PeerEvent_Stopped {
			continue
		}
		if len(resp) >= req.NumWant {
			break
		}
		if value.ID == peer.ID {
			continue
		}
		resp = append(resp, value)
	}
	root.mu.Unlock()

	return resp, nil
}

func (m *manager) Clean() int64 {
	now := time.Now().Unix()
	var ttl int64
	if config.AppConfig != nil {
		ttl = config.AppConfig.Tracker.TTL
	}
	expireBefore := now - ttl - wsExpiryGraceSeconds
	disableUA := common.DisableSaveUA()

	m.mu.RLock()
	roots := make([]*infoHashRoot, 0, len(m.infoHashMap))
	for _, root := range m.infoHashMap {
		roots = append(roots, root)
	}
	m.mu.RUnlock()

	var cleaned int64
	var toMaybeClose []*model.Conn
	var emptyRoots []*infoHashRoot
	for _, root := range roots {
		root.mu.Lock()
		if root.deleted {
			root.mu.Unlock()
			continue
		}
		if disableUA {
			for _, p := range root.peers {
				p.ClearUserAgent()
			}
		}
		if root.lastClean+ttl <= now {
			for key, p := range root.peers {
				conn := p.GetConn()
				if conn == nil || conn.IsClosed() || (ttl > 0 && int64(p.LastSeen) < expireBefore) {
					delete(root.peers, key)
					root.scrape.Remove(p.Left, p.Event)
					if conn != nil {
						p.ClearConnIf(conn)
						conn.UnregisterCloseCallback(model.ConnCallbackKey{
							InfoHash: root.infoHash,
							PeerID:   key,
						})
						toMaybeClose = append(toMaybeClose, conn)
					}
					cleaned++
				}
			}
			root.lastClean = now
		}
		if len(root.peers) == 0 {
			emptyRoots = append(emptyRoots, root)
		}
		root.mu.Unlock()
	}

	// Close unused expired connections outside all locks so shared transports stay open and callbacks cannot deadlock.
	for _, conn := range toMaybeClose {
		_ = conn.CloseIfUnused()
	}

	if len(emptyRoots) > 0 {
		m.mu.Lock()
		for _, target := range emptyRoots {
			r, ok := m.infoHashMap[target.infoHash]
			if !ok || r != target {
				continue
			}
			r.mu.Lock()
			if len(r.peers) == 0 {
				r.deleted = true
				delete(m.infoHashMap, target.infoHash)
			}
			r.mu.Unlock()
		}
		m.mu.Unlock()
	}

	return cleaned
}

func (m *manager) Scrape(_ context.Context, infoHash string) (*model.ScrapeFile, error) {
	root, ok := m.getRoot(infoHash)
	if !ok {
		return &model.ScrapeFile{
			Complete:   0,
			Incomplete: 0,
			Downloaded: 0,
			Seeder:     0,
		}, nil
	}
	return root.scrape.Snapshot(), nil
}

func (m *manager) AnswerToPeer(_ context.Context, infoHash string, peerID string, answerBody []byte) error {
	root, ok := m.getRoot(infoHash)
	if !ok {
		return errors.New("info hash not found")
	}
	root.mu.Lock()
	peer, ok := root.peers[peerID]
	root.mu.Unlock()
	if !ok {
		return errors.New("peer not found")
	}
	conn := peer.GetConn()
	if conn == nil {
		return errors.New("peer not connected")
	}
	resp := make(map[string]stdjson.RawMessage)
	if err := json.Unmarshal(answerBody, &resp); err != nil {
		return err
	}
	delete(resp, "to_peer_id")
	err := conn.WriteJSON(resp)
	if err != nil {
		if strings.Contains(err.Error(), "close") {
			peer.ClearConnIf(conn)
			return errors.New("remote peer offline")
		}
		return err
	}
	return nil
}
