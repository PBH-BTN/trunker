package websocket

import (
	"context"
	"errors"
	"math"
	"net"
	"strings"
	"time"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/utils"
	"github.com/PBH-BTN/trunker/utils/collections/mapx"
	"github.com/bytedance/gg/gcond"
	"github.com/bytedance/gopkg/util/gopool"
	json "github.com/bytedance/sonic"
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
	peerMap  mapx.SyncStringMap[*common.Peer]
	scrape   common.ScrapeCounter
}

func (r *infoHashRoot) loadOrStore(key string, peer *common.Peer) (*common.Peer, bool) {
	actual, loaded := r.peerMap.LoadOrStore(key, peer)
	if !loaded {
		r.scrape.Add(peer.Left, peer.Event)
	}
	return actual, loaded
}

func (r *infoHashRoot) loadAndDelete(key string) (*common.Peer, bool) {
	v, loaded := r.peerMap.LoadAndDelete(key)
	if loaded {
		r.scrape.Remove(v.Left, v.Event)
	}
	return v, loaded
}

func (r *infoHashRoot) delete(key string) bool {
	_, ok := r.loadAndDelete(key)
	return ok
}

func (m *manager) HandleAnnouncePeer(ctx context.Context, req *model.AnnounceRequest) ([]*common.Peer, error) {
	peer := &common.Peer{
		ID:         req.PeerID,
		IP:         net.ParseIP(req.IP),
		IPv4:       net.ParseIP(req.IPv4),
		IPv6:       net.ParseIP(req.IPv6),
		ClientIP:   req.ClientIP,
		Uploaded:   gcond.If(req.Uploaded >= 0, uint64(req.Uploaded), 0),
		Left:       gcond.If(req.Left >= 0, uint64(req.Uploaded), math.MaxUint64),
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

	root, ok := m.infoHashMap.LoadOrStoreLazy(req.InfoHash, func() *infoHashRoot {
		return &infoHashRoot{
			infoHash: req.InfoHash,
			peerMap:  mapx.NewSkipMap[*common.Peer](),
		}
	})
	peer.Conn.CloseCallback = func() {
		if v, ok := root.loadAndDelete(req.PeerID); ok {
			v.Conn = nil
		}
	}
	if !ok { // first seen torrent
		root.loadOrStore(peer.GetKey(), peer)
		return nil, nil
	}
	if peer.Event == common.PeerEvent_Stopped { // stopped peer must remove and return nothing
		_ = peer.Conn.Close()
		root.delete(peer.GetKey())
		return nil, nil
	}
	// add to peer list
	gopool.CtxGo(ctx, func() {
		if knownPeer, ok := root.peerMap.Load(peer.GetKey()); ok {
			oldLeft, oldEvent := knownPeer.Left, knownPeer.Event
			// update current record
			knownPeer.Uploaded = peer.Uploaded
			knownPeer.Downloaded = peer.Downloaded
			knownPeer.LastSeen = peer.LastSeen
			knownPeer.Event = peer.Event
			knownPeer.Left = peer.Left
			knownPeer.Event = peer.Event
			root.scrape.Update(oldLeft, oldEvent, peer.Left, peer.Event)
		} else {
			// new peer!
			root.loadOrStore(peer.GetKey(), peer)
		}
	})
	// get return
	resp := make([]*common.Peer, 0, utils.Positive(min(root.peerMap.Len(), req.NumWant)))
	root.peerMap.Range(func(_ string, value *common.Peer) bool {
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

	return resp, nil
}

func (m *manager) Scrape(_ context.Context, infoHash string) (*model.ScrapeFile, error) {
	root, ok := m.infoHashMap.Load(infoHash)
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

func (m *manager) AnswerToPeer(ctx context.Context, infoHash string, peerID string, answerBody []byte) error {
	root, ok := m.infoHashMap.Load(infoHash)
	if !ok {
		return errors.New("info hash not found")
	}
	peer, ok := root.peerMap.Load(peerID)
	if !ok {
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
			peer.Conn = nil
			return errors.New("remote peer offline")
		}
		return err
	}
	return nil
}
