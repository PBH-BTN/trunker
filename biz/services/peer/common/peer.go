package common

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
)

const (
	PeerFlagIPv6      uint8 = 1 << 0
	PeerFlagLeftZero  uint8 = 1 << 1
	PeerFlagValidAddr uint8 = 1 << 2
)

var (
	errInvalidAddress  = errors.New("invalid address")
	ErrInvalidPeerID   = errors.New("invalid peer_id length")
	ErrInvalidInfoHash = errors.New("invalid info_hash length")
)

// PeerKey is a fixed-size, pointer-free 20-byte BitTorrent peer_id.
type PeerKey [20]byte

// InfoHash is a fixed-size, pointer-free 20-byte BitTorrent info_hash.
type InfoHash [20]byte

// ToPeerKey converts s into a PeerKey by copying up to 20 bytes without length validation.
// Boundary inputs must use ParsePeerKey instead.
func ToPeerKey(s string) PeerKey {
	var k PeerKey
	copy(k[:], s)
	return k
}

// ToInfoHash converts s into an InfoHash by copying up to 20 bytes without length validation.
// Boundary inputs must use ParseInfoHash instead.
func ToInfoHash(s string) InfoHash {
	var h InfoHash
	copy(h[:], s)
	return h
}

func ParsePeerKey(s string) (PeerKey, error) {
	if len(s) != len(PeerKey{}) {
		return PeerKey{}, ErrInvalidPeerID
	}
	var k PeerKey
	copy(k[:], s)
	return k, nil
}

func ParseInfoHash(s string) (InfoHash, error) {
	if len(s) != len(InfoHash{}) {
		return InfoHash{}, ErrInvalidInfoHash
	}
	var h InfoHash
	copy(h[:], s)
	return h, nil
}

// Peer is a pointer-free, 48-byte value record stored in contiguous noscan slices.
type Peer struct {
	LastSeen uint32       // unix timestamp in seconds
	ID       PeerKey      // 20-byte raw peer_id
	Compact  [18]byte     // IPv4: [0:4] IP + [4:6] BE port; IPv6: [0:16] IP + [16:18] BE port
	Flags    uint8        // PeerFlag* bitmask
	Event    PeerEvent    // PeerEvent enum
	Source   model.Source // HTTP / UDP / WS
}

type PeerSource = model.Source
type PeerType = model.PeerType
type Offer = model.Offer
type OfferDetail = model.OfferDetail
type Conn = model.Conn

func UseAnnounceIP() bool {
	return config.AppConfig != nil && config.AppConfig.Tracker.UseAnnounceIP
}

func ValidateOptionalIPs(ipv4, ipv6 string) error {
	if ipv4 != "" {
		if a, err := netip.ParseAddr(ipv4); err == nil && !a.Is4() && !a.Is4In6() {
			return errInvalidAddress
		}
	}
	if ipv6 != "" {
		if a, err := netip.ParseAddr(ipv6); err == nil && (a.Is4() || a.Is4In6()) {
			return errInvalidAddress
		}
	}
	return nil
}

func ResolvePeerAddr(ip, ipv4, ipv6 string, clientIP net.IP, useAnnounceIP bool) (netip.Addr, error) {
	var clientAddr netip.Addr
	if len(clientIP) > 0 {
		if a, ok := netip.AddrFromSlice(clientIP); ok {
			clientAddr = a.Unmap()
		}
	}
	return ResolvePeerAddrFromClient(ip, ipv4, ipv6, clientAddr, useAnnounceIP)
}

func ResolvePeerAddrFromClient(ip, ipv4, ipv6 string, clientAddr netip.Addr, useAnnounceIP bool) (netip.Addr, error) {
	var v4, v6 netip.Addr
	if ipv4 != "" {
		if a, err := netip.ParseAddr(ipv4); err == nil {
			if !a.Is4() && !a.Is4In6() {
				return netip.Addr{}, errInvalidAddress
			}
			v4 = a
		}
	}
	if ipv6 != "" {
		if a, err := netip.ParseAddr(ipv6); err == nil {
			if a.Is4() || a.Is4In6() {
				return netip.Addr{}, errInvalidAddress
			}
			v6 = a
		}
	}
	if useAnnounceIP {
		if ip != "" {
			if a, err := netip.ParseAddr(ip); err == nil {
				return a.Unmap(), nil
			}
		}
		if v4.IsValid() {
			return v4.Unmap(), nil
		}
		if v6.IsValid() {
			return v6.Unmap(), nil
		}
	}
	if clientAddr.IsValid() {
		return clientAddr.Unmap(), nil
	}
	return netip.Addr{}, nil
}

func AddrFromRawIPs(ip, ipv4, ipv6, clientIP []byte, useAnnounceIP bool) netip.Addr {
	if useAnnounceIP {
		if len(ip) > 0 {
			if a, ok := netip.AddrFromSlice(ip); ok {
				return a.Unmap()
			}
		}
		if len(ipv4) > 0 {
			if a, ok := netip.AddrFromSlice(ipv4); ok {
				return a.Unmap()
			}
		}
		if len(ipv6) > 0 {
			if a, ok := netip.AddrFromSlice(ipv6); ok {
				return a.Unmap()
			}
		}
	}
	if len(clientIP) > 0 {
		if a, ok := netip.AddrFromSlice(clientIP); ok {
			return a.Unmap()
		}
	}
	return netip.Addr{}
}

func NewPeer(id PeerKey, addr netip.Addr, port uint16, leftZero bool, event PeerEvent, source model.Source, lastSeen uint32) Peer {
	p := Peer{
		LastSeen: lastSeen,
		ID:       id,
		Event:    event,
		Source:   source,
	}
	p.SetAddrPort(addr, port)
	p.SetLeftZero(leftZero)
	return p
}

func (p *Peer) SetAddrPort(addr netip.Addr, port uint16) {
	if !addr.IsValid() {
		p.Flags &^= PeerFlagValidAddr | PeerFlagIPv6
		clear(p.Compact[:])
		return
	}
	addr = addr.Unmap()
	p.Flags |= PeerFlagValidAddr
	if addr.Is4() {
		p.Flags &^= PeerFlagIPv6
		a4 := addr.As4()
		copy(p.Compact[0:4], a4[:])
		binary.BigEndian.PutUint16(p.Compact[4:6], port)
		clear(p.Compact[6:])
		return
	}
	p.Flags |= PeerFlagIPv6
	a16 := addr.As16()
	copy(p.Compact[0:16], a16[:])
	binary.BigEndian.PutUint16(p.Compact[16:18], port)
}

func (p *Peer) IsIPv6() bool {
	return p.Flags&PeerFlagIPv6 != 0
}

func (p *Peer) HasValidAddr() bool {
	return p.Flags&PeerFlagValidAddr != 0
}

func (p *Peer) IsLeftZero() bool {
	return p.Flags&PeerFlagLeftZero != 0
}

func (p *Peer) SetLeftZero(leftZero bool) {
	if leftZero {
		p.Flags |= PeerFlagLeftZero
	} else {
		p.Flags &^= PeerFlagLeftZero
	}
}

func (p *Peer) LeftForScrape() uint64 {
	if p.IsLeftZero() {
		return 0
	}
	return 1
}

func (p *Peer) Addr() netip.Addr {
	if !p.HasValidAddr() {
		return netip.Addr{}
	}
	if p.IsIPv6() {
		var a16 [16]byte
		copy(a16[:], p.Compact[0:16])
		return netip.AddrFrom16(a16)
	}
	var a4 [4]byte
	copy(a4[:], p.Compact[0:4])
	return netip.AddrFrom4(a4)
}

func (p *Peer) Port() uint16 {
	if !p.HasValidAddr() {
		return 0
	}
	if p.IsIPv6() {
		return binary.BigEndian.Uint16(p.Compact[16:18])
	}
	return binary.BigEndian.Uint16(p.Compact[4:6])
}

func (p *Peer) IDString() string {
	return string(p.ID[:])
}

func (p *Peer) GetIP() net.IP {
	if !p.HasValidAddr() {
		return nil
	}
	if p.IsIPv6() {
		ip := make(net.IP, net.IPv6len)
		copy(ip, p.Compact[0:16])
		return ip
	}
	ip := make(net.IP, net.IPv4len)
	copy(ip, p.Compact[0:4])
	return ip
}

func (p *Peer) IsConnectable() bool {
	addr := p.Addr()
	if !addr.IsValid() {
		return false
	}
	port := p.Port()
	return !(addr.IsPrivate() || addr.IsLoopback() || port == 0 || port == 1)
}

func (p *Peer) ToModel() *model.Peer {
	if p == nil {
		return nil
	}
	ip := ""
	if addr := p.Addr(); addr.IsValid() {
		ip = addr.String()
	}
	return &model.Peer{
		ID:   p.IDString(),
		IP:   ip,
		Port: int(p.Port()),
	}
}

func (p Peer) MarshalJSON() ([]byte, error) {
	ip := ""
	if addr := p.Addr(); addr.IsValid() {
		ip = addr.String()
	}
	return json.Marshal(struct {
		ID       string       `json:"id"`
		IP       string       `json:"ip"`
		Port     uint16       `json:"port"`
		LastSeen time.Time    `json:"lastSeen"`
		Left     uint64       `json:"left"`
		Event    PeerEvent    `json:"event"`
		Source   model.Source `json:"source"`
	}{
		ID:       p.IDString(),
		IP:       ip,
		Port:     p.Port(),
		LastSeen: time.Unix(int64(p.LastSeen), 0),
		Left:     p.LeftForScrape(),
		Event:    p.Event,
		Source:   p.Source,
	})
}

// PeerDetail carries optional User-Agent metadata alongside a pointer-free Peer
// for cold paths (admin GetPeers, RPC GetPeer, persistence).
type PeerDetail struct {
	Peer
	UserAgent string
}

func (p PeerDetail) MarshalJSON() ([]byte, error) {
	ip := ""
	if addr := p.Addr(); addr.IsValid() {
		ip = addr.String()
	}
	return json.Marshal(struct {
		ID        string       `json:"id"`
		IP        string       `json:"ip"`
		Port      uint16       `json:"port"`
		LastSeen  time.Time    `json:"lastSeen"`
		Left      uint64       `json:"left"`
		Event     PeerEvent    `json:"event"`
		Source    model.Source `json:"source"`
		UserAgent string       `json:"userAgent,omitempty"`
	}{
		ID:        p.IDString(),
		IP:        ip,
		Port:      p.Port(),
		LastSeen:  time.Unix(int64(p.LastSeen), 0),
		Left:      p.LeftForScrape(),
		Event:     p.Event,
		Source:    p.Source,
		UserAgent: p.UserAgent,
	})
}

func PeersToCompact(peerList []Peer) ([]byte, []byte) {
	n4, n6 := 0, 0
	for i := range peerList {
		if !peerList[i].HasValidAddr() {
			continue
		}
		if peerList[i].IsIPv6() {
			n6++
		} else {
			n4++
		}
	}
	var peers []byte
	var peers6 []byte
	if n4 > 0 {
		peers = make([]byte, 0, n4*6)
	}
	if n6 > 0 {
		peers6 = make([]byte, 0, n6*18)
	}
	for i := range peerList {
		if !peerList[i].HasValidAddr() {
			continue
		}
		if peerList[i].IsIPv6() {
			peers6 = append(peers6, peerList[i].Compact[:18]...)
		} else {
			peers = append(peers, peerList[i].Compact[:6]...)
		}
	}
	return peers, peers6
}

type PeerEvent = model.PeerEvent

const (
	PeerEvent_Unknown   = model.PeerEventUnknown
	PeerEvent_Started   = model.PeerEventStarted
	PeerEvent_Stopped   = model.PeerEventStopped
	PeerEvent_Completed = model.PeerEventCompleted
)

func ParsePeerEvent(s string) PeerEvent {
	return model.ParsePeerEvent(s)
}
