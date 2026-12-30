package local

import (
	"context"
	"sync"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/bytedance/gopkg/lang/fastrand"
)

type InfoHashRoot struct {
	mu          sync.Mutex
	infoHash    common.InfoHash
	idx         map[common.PeerKey]int32 // noscan buckets
	peers       []common.Peer            // noscan contiguous slice
	uas         []common.UAHandle        // lazy parallel slice: len == 0 || len == len(peers)
	evictCursor int32                    // ring-buffer eviction cursor
	lastClean   int64                    // unix seconds
	scrape      common.ScrapeCounter
}

func NewInfoHashRoot(infoHash common.InfoHash) *InfoHashRoot {
	return &InfoHashRoot{
		infoHash:  infoHash,
		idx:       make(map[common.PeerKey]int32),
		lastClean: time.Now().Unix(),
	}
}

func (i *InfoHashRoot) Len() int {
	i.mu.Lock()
	n := len(i.peers)
	i.mu.Unlock()
	return n
}

func (i *InfoHashRoot) Load(key common.PeerKey) (common.Peer, bool) {
	i.mu.Lock()
	pos, ok := i.idx[key]
	if !ok {
		i.mu.Unlock()
		return common.Peer{}, false
	}
	p := i.peers[pos]
	i.mu.Unlock()
	return p, true
}

func (i *InfoHashRoot) Delete(key common.PeerKey) bool {
	_, ok := i.LoadAndDelete(key)
	return ok
}

func (i *InfoHashRoot) LoadAndDelete(key common.PeerKey) (common.Peer, bool) {
	i.mu.Lock()
	pos, ok := i.idx[key]
	if !ok {
		i.mu.Unlock()
		return common.Peer{}, false
	}
	removed := i.removeAtLocked(pos)
	i.mu.Unlock()
	return removed, true
}

func (i *InfoHashRoot) setUALocked(pos int, ua common.UAHandle) {
	var zero common.UAHandle
	if ua == zero {
		if len(i.uas) > 0 {
			i.uas[pos] = zero
		}
		return
	}
	if len(i.uas) == 0 {
		i.uas = make([]common.UAHandle, len(i.peers), cap(i.peers))
	}
	i.uas[pos] = ua
}

// appendUALocked must be called immediately after appending to i.peers.
func (i *InfoHashRoot) appendUALocked(ua common.UAHandle) {
	var zero common.UAHandle
	if len(i.uas) > 0 {
		i.uas = append(i.uas, ua)
		return
	}
	if ua != zero {
		i.uas = make([]common.UAHandle, len(i.peers), cap(i.peers))
		i.uas[len(i.peers)-1] = ua
	}
}

func (i *InfoHashRoot) Store(peer common.Peer, ua common.UAHandle) {
	i.mu.Lock()
	if pos, ok := i.idx[peer.ID]; ok {
		old := i.peers[pos]
		i.scrape.Update(old.LeftForScrape(), old.Event, peer.LeftForScrape(), peer.Event)
		i.peers[pos] = peer
		i.setUALocked(int(pos), ua)
		i.mu.Unlock()
		return
	}
	i.insertLocked(peer, ua, 0)
	i.mu.Unlock()
}

func (i *InfoHashRoot) removeAtLocked(pos int32) common.Peer {
	lastIdx := len(i.peers) - 1
	removed := i.peers[pos]
	delete(i.idx, removed.ID)
	i.scrape.Remove(removed.LeftForScrape(), removed.Event)
	if int(pos) != lastIdx {
		moved := i.peers[lastIdx]
		i.peers[pos] = moved
		i.idx[moved.ID] = pos
	}
	i.peers = i.peers[:lastIdx]
	if len(i.uas) > 0 {
		if int(pos) != lastIdx {
			i.uas[pos] = i.uas[lastIdx]
		}
		var zero common.UAHandle
		i.uas[lastIdx] = zero // clear reference so GC can reclaim the unique handle
		i.uas = i.uas[:lastIdx]
	}
	return removed
}

func (i *InfoHashRoot) insertLocked(peer common.Peer, ua common.UAHandle, maxPeers int) {
	if maxPeers > 0 && len(i.peers) >= maxPeers {
		slot := int(i.evictCursor) % len(i.peers)
		evicted := i.peers[slot]
		delete(i.idx, evicted.ID)
		i.scrape.Remove(evicted.LeftForScrape(), evicted.Event)
		i.peers[slot] = peer
		i.setUALocked(slot, ua)
		i.idx[peer.ID] = int32(slot)
		i.scrape.Add(peer.LeftForScrape(), peer.Event)
		i.evictCursor = int32((slot + 1) % len(i.peers))
		return
	}
	pos := int32(len(i.peers))
	i.peers = append(i.peers, peer)
	i.appendUALocked(ua)
	i.idx[peer.ID] = pos
	i.scrape.Add(peer.LeftForScrape(), peer.Event)
}

func (i *InfoHashRoot) Announce(peer common.Peer, ua common.UAHandle, numWant int, maxPeers int, expireBefore uint32) []common.Peer {
	var zeroUA common.UAHandle
	disableUA := common.DisableSaveUA()

	i.mu.Lock()
	if pos, ok := i.idx[peer.ID]; ok {
		old := i.peers[pos]
		i.scrape.Update(old.LeftForScrape(), old.Event, peer.LeftForScrape(), peer.Event)
		if peer.IsConnectable() {
			i.peers[pos] = peer
		} else {
			old.LastSeen = peer.LastSeen
			old.Event = peer.Event
			old.Source = peer.Source
			old.SetLeftZero(peer.IsLeftZero())
			i.peers[pos] = old
		}
		if disableUA {
			i.setUALocked(int(pos), zeroUA)
		} else if ua != zeroUA {
			i.setUALocked(int(pos), ua)
		}
	} else if peer.IsConnectable() {
		if disableUA {
			ua = zeroUA
		}
		i.insertLocked(peer, ua, maxPeers)
	}

	n := len(i.peers)
	if numWant <= 0 || n == 0 {
		i.mu.Unlock()
		return nil
	}

	resp := make([]common.Peer, 0, min(n, numWant))
	start := int(fastrand.Uint32n(uint32(n)))
	for j := 0; j < n && len(resp) < numWant; j++ {
		pos := start + j
		if pos >= n {
			pos -= n
		}
		p := i.peers[pos]
		if p.ID == peer.ID || p.Event == common.PeerEvent_Stopped {
			continue
		}
		if expireBefore > 0 && p.LastSeen < expireBefore {
			continue
		}
		resp = append(resp, p)
	}
	i.mu.Unlock()
	return resp
}

func (i *InfoHashRoot) SnapshotPeers() []common.Peer {
	i.mu.Lock()
	if len(i.peers) == 0 {
		i.mu.Unlock()
		return []common.Peer{}
	}
	out := make([]common.Peer, len(i.peers))
	copy(out, i.peers)
	i.mu.Unlock()
	return out
}

func (i *InfoHashRoot) SnapshotPeerDetails() []common.PeerDetail {
	i.mu.Lock()
	n := len(i.peers)
	if n == 0 {
		i.mu.Unlock()
		return []common.PeerDetail{}
	}
	hasUA := len(i.uas) == n
	out := make([]common.PeerDetail, n)
	for idx := 0; idx < n; idx++ {
		out[idx].Peer = i.peers[idx]
		if hasUA {
			out[idx].UserAgent = common.UAValue(i.uas[idx])
		}
	}
	i.mu.Unlock()
	return out
}

func (i *InfoHashRoot) Range(f func(key common.PeerKey, value common.Peer, ua string) bool) {
	snapshot := i.SnapshotPeerDetails()
	for idx := range snapshot {
		if !f(snapshot[idx].ID, snapshot[idx].Peer, snapshot[idx].UserAgent) {
			return
		}
	}
}

type Manager struct {
	mu          sync.RWMutex
	infoHashMap map[common.InfoHash]*InfoHashRoot
}

func NewLocalManger() *Manager {
	return &Manager{
		infoHashMap: make(map[common.InfoHash]*InfoHashRoot),
	}
}

func (m *Manager) getRoot(ih common.InfoHash) (*InfoHashRoot, bool) {
	m.mu.RLock()
	root, ok := m.infoHashMap[ih]
	m.mu.RUnlock()
	return root, ok
}

func (m *Manager) getOrCreateRoot(ih common.InfoHash) (*InfoHashRoot, bool) {
	m.mu.RLock()
	root, ok := m.infoHashMap[ih]
	m.mu.RUnlock()
	if ok {
		return root, true
	}

	m.mu.Lock()
	root, ok = m.infoHashMap[ih]
	if !ok {
		root = NewInfoHashRoot(ih)
		m.infoHashMap[ih] = root
	}
	m.mu.Unlock()
	return root, ok
}

func (m *Manager) HandleAnnouncePeer(_ context.Context, req *model.AnnounceRequest) ([]common.Peer, error) {
	addr, err := common.ResolvePeerAddr(req.IP, req.IPv4, req.IPv6, req.ClientIP, common.UseAnnounceIP())
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	peer := common.NewPeer(
		common.ToPeerKey(req.PeerID),
		addr,
		uint16(req.Port),
		req.Left == 0,
		common.ParsePeerEvent(req.Event),
		req.Source,
		uint32(now),
	)
	var ua common.UAHandle
	if !common.DisableSaveUA() && req.UserAgent != "" {
		ua = common.MakeUA(req.UserAgent)
	}

	ih := common.ToInfoHash(req.InfoHash)
	if peer.Event == common.PeerEvent_Stopped {
		if root, ok := m.getRoot(ih); ok {
			root.Delete(peer.ID)
		}
		return nil, nil
	}

	var maxPeers int
	var ttl int64
	if config.AppConfig != nil {
		maxPeers = config.AppConfig.Tracker.Memory.MaxPeersPerTorrent
		ttl = config.AppConfig.Tracker.TTL
	}

	root, existed := m.getOrCreateRoot(ih)
	if !existed {
		if peer.IsConnectable() {
			root.Announce(peer, ua, 0, maxPeers, 0)
		}
		return nil, nil
	}

	var expireBefore uint32
	if ttl > 0 && now > ttl {
		expireBefore = uint32(now - ttl)
	}
	return root.Announce(peer, ua, req.NumWant, maxPeers, expireBefore), nil
}

func (m *Manager) Scrape(_ context.Context, infoHash string) (*model.ScrapeFile, error) {
	root, ok := m.getRoot(common.ToInfoHash(infoHash))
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

func (m *Manager) GetStatistic(_ context.Context) *common.StatisticInfo {
	m.mu.RLock()
	totalTorrents := uint64(len(m.infoHashMap))
	roots := make([]*InfoHashRoot, 0, len(m.infoHashMap))
	for _, root := range m.infoHashMap {
		roots = append(roots, root)
	}
	m.mu.RUnlock()

	var peerCount uint64
	for _, root := range roots {
		peerCount += uint64(root.Len())
	}
	return &common.StatisticInfo{
		TotalTorrents: totalTorrents,
		TotalPeers:    peerCount,
	}
}

func (m *Manager) RangeMap(f func(key common.InfoHash, value *InfoHashRoot) bool) {
	m.mu.RLock()
	type entry struct {
		key  common.InfoHash
		root *InfoHashRoot
	}
	snapshot := make([]entry, 0, len(m.infoHashMap))
	for k, v := range m.infoHashMap {
		snapshot = append(snapshot, entry{key: k, root: v})
	}
	m.mu.RUnlock()

	for _, e := range snapshot {
		if !f(e.key, e.root) {
			return
		}
	}
}

// DirectStore stores a peer directly without connectable or eviction checks.
func (m *Manager) DirectStore(infoHash string, peer common.Peer) {
	m.DirectStoreWithUA(infoHash, peer, "")
}

// DirectStoreWithUA stores a peer and optional User-Agent without connectable or eviction checks.
func (m *Manager) DirectStoreWithUA(infoHash string, peer common.Peer, ua string) {
	var uaHandle common.UAHandle
	if !common.DisableSaveUA() && ua != "" {
		uaHandle = common.MakeUA(ua)
	}
	ih := common.ToInfoHash(infoHash)
	root, _ := m.getOrCreateRoot(ih)
	root.Store(peer, uaHandle)
}

func (m *Manager) StoreToPersist() {
	panic("please use mux to persist")
}

func (m *Manager) LoadFromPersist() {
	panic("please use mux to persist")
}

func (m *Manager) BanInfoHash(_ context.Context, infoHash string) error {
	// ban process in the mux, we just delete at here
	m.mu.Lock()
	delete(m.infoHashMap, common.ToInfoHash(infoHash))
	m.mu.Unlock()
	return nil
}

func (m *Manager) BanPeer(_ context.Context, _ string) error {
	// do nothing, let its ttl end
	return nil
}

func (m *Manager) ClearBanInfoHash() {
	// do nothing
}

func (m *Manager) ClearBanPeer() {
	// do nothing
}

func (m *Manager) GetPeers(_ context.Context, infoHash string) ([]common.PeerDetail, error) {
	root, ok := m.getRoot(common.ToInfoHash(infoHash))
	if !ok {
		return []common.PeerDetail{}, nil
	}
	return root.SnapshotPeerDetails(), nil
}

func (m *Manager) DeleteInfoHash(_ context.Context, infoHash string) error {
	m.mu.Lock()
	delete(m.infoHashMap, common.ToInfoHash(infoHash))
	m.mu.Unlock()
	return nil
}
