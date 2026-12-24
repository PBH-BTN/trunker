package common

import (
	"encoding/binary"
	"net"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
)

type Peer struct {
	IP         net.IP
	IPv4       net.IP
	IPv6       net.IP
	ClientIP   net.IP
	LastSeen   time.Time      `json:"lastSeen"`
	Offers     []*model.Offer `json:"offers"`
	ID         string
	UserAgent  string
	Port       int
	Left       uint64
	LeftPresent bool `json:"-"`
	Uploaded   uint64      `json:"uploaded"`
	Downloaded uint64      `json:"downloaded"`
	Conn       *model.Conn `json:"-"`
	Type       model.PeerType
	Event      PeerEvent
	seeder     bool
	Sequence   uint64 `json:"-"`
	Source     model.Source
}

type PeerSource = model.Source
type PeerType = model.PeerType
type Offer = model.Offer
type OfferDetail = model.OfferDetail
type Conn = model.Conn

func (p *Peer) ToModel() *model.Peer {
	if p == nil {
		return nil
	}
	return &model.Peer{
		ID:   p.ID,
		IP:   p.GetIP().String(),
		Port: p.Port,
	}
}

func PeersToCompact(peerList []*Peer) ([]byte, []byte) {
	var peers []byte
	var peers6 []byte
	port := make([]byte, 2)
	for _, peer := range peerList {
		if ip := peer.GetIP().To4(); ip != nil { // IPv4 address
			binary.BigEndian.PutUint16(port, uint16(peer.Port))
			peers = append(peers, ip...)
			peers = append(peers, port...)
		} else if ip := peer.GetIP().To16(); ip != nil { // IPv6 address
			binary.BigEndian.PutUint16(port, uint16(peer.Port))
			peers6 = append(peers6, ip...)
			peers6 = append(peers6, port...)
		}
	}
	return peers, peers6
}

func (p *Peer) GetIP() net.IP {
	if config.AppConfig.Tracker.UseAnnounceIP {
		if p.IP != nil {
			return p.IP
		}
		if p.IPv4 != nil {
			return p.IPv4
		}
		if p.IPv6 != nil {
			return p.IPv6
		}
	}
	if p.ClientIP != nil {
		return p.ClientIP
	}
	return net.IP{}
}

func (p *Peer) GetKey() string {
	return p.ID
}

type PeerEvent int8

const (
	PeerEvent_Unknown PeerEvent = iota
	PeerEvent_Started
	PeerEvent_Stopped
	PeerEvent_Completed
	PeerEvent_Paused
)

func ParsePeerEvent(s string) PeerEvent {
	switch s {
	case "started":
		return PeerEvent_Started
	case "stopped":
		return PeerEvent_Stopped
	case "completed":
		return PeerEvent_Completed
	case "paused":
		return PeerEvent_Paused
	default:
		return PeerEvent_Unknown
	}
}

func (p *Peer) IsSeeder() bool {
	if p == nil || p.Event == PeerEvent_Stopped {
		return false
	}
	return p.Left == 0 || p.Event == PeerEvent_Completed || p.seeder
}

// PreserveSeederStatus retains completion when a paused or omitted-left announce cannot replace it.
func (p *Peer) PreserveSeederStatus(previous *Peer) {
	if p.Event == PeerEvent_Unknown && !p.LeftPresent {
		p.Event = previous.Event
	}
	if previous.IsSeeder() && (p.Event == PeerEvent_Paused || !p.LeftPresent) {
		p.seeder = true
	}
	if !p.LeftPresent {
		p.Left = previous.Left
		p.LeftPresent = previous.LeftPresent
	}
}

// SetSeederStatusFrom copies the effective completion state from an announce.
func (p *Peer) SetSeederStatusFrom(announced *Peer) {
	p.seeder = announced.IsSeeder()
}

// SetSeederStatus restores a persisted effective completion state.
func (p *Peer) SetSeederStatus(seeder bool) {
	p.seeder = seeder
}

// CanReceiveOffersFrom reports whether receiver may receive offers from sender.
func CanReceiveOffersFrom(sender, receiver *Peer) bool {
	return sender != nil && receiver != nil && (!sender.IsSeeder() || !receiver.IsSeeder())
}

func (e PeerEvent) String() string {
	switch e {
	case PeerEvent_Started:
		return "started"
	case PeerEvent_Stopped:
		return "stopped"
	case PeerEvent_Completed:
		return "completed"
	case PeerEvent_Paused:
		return "paused"
	default:
		return "unknown"
	}
}

// IsPeerConnectable Check If Peer is connectable
func IsPeerConnectable(peer *Peer) bool {
	if peer.Type == model.PeerTypeBittorrent {
		return !(peer.GetIP().IsPrivate() || peer.GetIP().IsLoopback() || peer.Port == 0 || peer.Port == 1)
	} else if peer.Type == model.PeerTypeWebtorrent {
		return len(peer.Offers) > 0
	}
	return false
}
