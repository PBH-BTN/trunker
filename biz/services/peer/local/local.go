package local

import (
	"context"
	"errors"
	"math"
	"net"
	"sync/atomic"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/biz/services/producer"
	"github.com/PBH-BTN/trunker/service/cache"
	"github.com/PBH-BTN/trunker/utils"
	"github.com/PBH-BTN/trunker/utils/collections/mapx"
	"github.com/bytedance/gg/gcond"
	"github.com/bytedance/gopkg/util/gopool"
)

type InfoHashRoot struct {
	peerMap       [3]mapx.SyncStringMap[*common.Peer] // always keep 3 map, one for write, one for readonly and one keeps empty
	lastClean     time.Time
	infoHash      string
	currentActive uint32
}

func NewInfoHashRoot(infoHash string) *InfoHashRoot {
	return &InfoHashRoot{
		currentActive: 0,
		peerMap: [3]mapx.SyncStringMap[*common.Peer]{
			mapx.NewSkipMap[*common.Peer](),
			mapx.NewSkipMap[*common.Peer](),
			mapx.NewSkipMap[*common.Peer](),
		},
		lastClean: time.Now(),
		infoHash:  infoHash,
	}
}

func (i *InfoHashRoot) Load(key string) (*common.Peer, bool) {
	for _, peerMap := range i.peerMap {
		if v, ok := peerMap.Load(key); ok {
			return v, ok
		}
	}
	return nil, false
}

func (i *InfoHashRoot) LoadAndDelete(key string) (*common.Peer, bool) {
	var foundPeer *common.Peer
	var found bool
	for _, peerMap := range i.peerMap {
		if v, ok := peerMap.LoadAndDelete(key); ok {
			found = true
			if foundPeer == nil || v.LastSeen.After(foundPeer.LastSeen) {
				foundPeer = v
			}
		}
	}
	return foundPeer, found
}

func (i *InfoHashRoot) Delete(key string) bool {
	result := false
	for _, peerMap := range i.peerMap {
		result = result || peerMap.Delete(key)
	}
	return result
}

func (i *InfoHashRoot) LoadOrStore(key string, peer *common.Peer) (*common.Peer, bool) {
	return i.peerMap[i.currentActive].LoadOrStore(key, peer)
}

func (i *InfoHashRoot) Store(key string, peer *common.Peer) {
	i.peerMap[i.currentActive].Store(key, peer)
}

func (i *InfoHashRoot) Len() int {
	count := 0
	for _, s := range i.peerMap {
		count += s.Len()
	}
	return count
}

type Manager struct {
	infoHashMap mapx.SyncStringMap[*InfoHashRoot]
}

func NewLocalManger() *Manager {
	return &Manager{
		infoHashMap: mapx.NewSkipMap[*InfoHashRoot](),
	}
}

func (m *Manager) HandleAnnouncePeer(ctx context.Context, req *model.AnnounceRequest) ([]*common.Peer, error) {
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

	root, ok := m.infoHashMap.LoadOrStoreLazy(req.InfoHash, func() *InfoHashRoot {
		return NewInfoHashRoot(req.InfoHash)
	})
	if peer.Type == model.PeerTypeWebtorrent && req.Conn != nil {
		peer.Conn.SetCloseCallback(req.InfoHash, func() {
			if v, ok := root.LoadAndDelete(req.PeerID); ok {
				v.Conn = nil
			}
		})
	}
	if !ok { // first seen torrent
		if common.IsPeerConnectable(peer) {
			if peer.Event != common.PeerEvent_Stopped {
				root.LoadOrStore(peer.GetKey(), peer)
			}
		}
		gopool.CtxGo(ctx, func() { producer.SendPeerEvent(ctx, req.InfoHash, peer) })
		return nil, nil
	}
	if peer.Event == common.PeerEvent_Stopped { // stopped peer must remove and return nothing
		root.LoadAndDelete(peer.GetKey())
		return nil, nil
	}
	// add to peer list
	gopool.CtxGo(ctx, func() {
		if knownPeer, ok := root.LoadAndDelete(peer.GetKey()); ok {
			// Preserve omitted fields and completion state before updating the record.
			peer.PreserveSeederStatus(knownPeer)
			if (knownPeer.Left != 0 && peer.Left == 0) || (peer.Event != common.PeerEvent_Unknown && knownPeer.Event != peer.Event) {
				gopool.CtxGo(ctx, func() { producer.SendPeerEvent(ctx, req.InfoHash, peer) })
			}
			knownPeer.Uploaded = peer.Uploaded
			knownPeer.Downloaded = peer.Downloaded
			knownPeer.LastSeen = peer.LastSeen
			if peer.Event != common.PeerEvent_Unknown || peer.LeftPresent {
				knownPeer.Event = peer.Event
			}
			if peer.LeftPresent {
				knownPeer.Left = peer.Left
				knownPeer.LeftPresent = true
			}
			knownPeer.SetSeederStatusFrom(peer)
			root.Store(knownPeer.GetKey(), knownPeer)
		} else {
			// new peer!
			if common.IsPeerConnectable(peer) { // skip private ip
				root.LoadOrStore(peer.GetKey(), peer)
				gopool.CtxGo(ctx, func() { producer.SendPeerEvent(ctx, req.InfoHash, peer) })
			}
		}
	})
	expireTime := time.Now().Add(time.Duration(-1*config.AppConfig.Tracker.TTL) * time.Second)
	expiredPeer := make([]string, 0)
	// get return
	resp := make([]*common.Peer, 0, utils.Positive(min(root.Len(), req.NumWant)))
	root.Range(func(k string, value *common.Peer) bool {
		if expireTime.After(value.LastSeen) { // expired peer
			expiredPeer = append(expiredPeer, k)
			return true
		}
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

		if len(resp) >= req.NumWant {
			return false
		}
		if value.ID == peer.ID {
			return true
		}
		resp = append(resp, value)
		return true
	})
	if len(expiredPeer) > 0 { // clear expired peer
		gopool.CtxGo(ctx, func() {
			for _, k := range expiredPeer {
				root.Delete(k)
			}
		})
	}
	if root.peerMap[root.currentActive].Len() > config.AppConfig.Tracker.Memory.MaxPeersPerTorrent/2 { // reach max, start to eject
		current := root.currentActive
		if atomic.CompareAndSwapUint32(&root.currentActive, current, (current+1)%3) { // write head switch to next
			// empty the oldest map
			root.peerMap[(current+2)%3] = mapx.NewSkipMap[*common.Peer]()
		}
	}

	return resp, nil
}

func (m *Manager) Scrape(ctx context.Context, infoHash string) (*model.ScrapeFile, error) {
	root, ok := m.infoHashMap.Load(infoHash)
	if !ok {
		return &model.ScrapeFile{
			Complete:   0,
			Incomplete: 0,
			Downloaded: 0,
			Seeder:     0,
		}, nil
	}
	if config.AppConfig.Cache.Enable {
		if v, ok := cache.Get[model.ScrapeFile](ctx, "scrape_"+infoHash); ok {
			return v, nil
		}
	}
	expireTime := time.Now().Add(time.Duration(-1*config.AppConfig.Tracker.TTL) * time.Second)
	expiredPeer := make([]string, 0)
	var complete, incomplete, downloaded, seeder atomic.Int64
	for _, s := range root.peerMap {
		s.Range(func(k string, value *common.Peer) bool {
			if expireTime.After(value.LastSeen) { // expired peer
				expiredPeer = append(expiredPeer, k)
				return true
			}
			if value.IsSeeder() {
				complete.Add(1)
				seeder.Add(1)
				// Downloaded remains tied to an explicit zero-left report.
				if value.Left == 0 {
					downloaded.Add(1)
				}
			} else {
				incomplete.Add(1)
			}

			return true
		})
	}
	if len(expiredPeer) > 0 { // clear expired peer
		gopool.CtxGo(ctx, func() {
			for _, k := range expiredPeer {
				root.Delete(k)
			}
		})
	}
	ret := &model.ScrapeFile{
		Seeder:     int(seeder.Load()),
		Complete:   int(complete.Load()),
		Incomplete: int(incomplete.Load()),
		Downloaded: int(downloaded.Load()),
	}
	if config.AppConfig.Cache.Enable {
		_ = cache.Set(ctx, "scrape_"+infoHash, ret, time.Minute*5)
	}
	return ret, nil
}

func (m *Manager) GetStatistic(_ context.Context) *common.StatisticInfo {
	peerCount := 0
	m.infoHashMap.Range(func(_ string, value *InfoHashRoot) bool {
		peerCount += value.Len()
		return true
	})
	return &common.StatisticInfo{
		TotalTorrents: uint64(m.infoHashMap.Len()),
		TotalPeers:    uint64(peerCount),
	}
}

func (m *Manager) RangeMap(f func(key string, value *InfoHashRoot) bool) {
	m.infoHashMap.Range(f)
}

// DirectStore Store directly, no check, unsafe
func (m *Manager) DirectStore(infoHash string, peer *common.Peer) {
	root, _ := m.infoHashMap.LoadOrStoreLazy(infoHash, func() *InfoHashRoot {
		return NewInfoHashRoot(infoHash)
	})
	root.Store(peer.GetKey(), peer)
}

func (i *InfoHashRoot) Range(f func(key string, value *common.Peer) bool) {
	for _, s := range i.peerMap {
		s.Range(f)
	}
}

func (m *Manager) StoreToPersist() {
	panic("please use mux to persist")
}

func (m *Manager) LoadFromPersist() {
	panic("please use mux to persist")
}

func (m *Manager) BanInfoHash(_ context.Context, infoHash string) error {
	// ban process in the mux, we just delete at here
	m.infoHashMap.Delete(infoHash)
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

func (m *Manager) GetPeers(_ context.Context, infoHash string) ([]*common.Peer, error) {
	peerMap, ok := m.infoHashMap.Load(infoHash)
	if !ok {
		return []*common.Peer{}, nil
	}
	return utils.SkipMapToSlice(peerMap), nil
}

func (m *Manager) DeleteInfoHash(_ context.Context, infoHash string) error {
	m.infoHashMap.Delete(infoHash)
	return nil
}
