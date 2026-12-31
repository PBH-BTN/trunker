package rpc

import (
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/kitex_gen/pbh/btn/trunker"
	"github.com/bytedance/gg/gslice"
)

func announceRequestCommonToIDL(req *model.AnnounceRequest) *trunker.AnnounceRequest {
	if req == nil {
		return nil
	}
	ipv4, ipv6 := req.IPv4, req.IPv6
	if req.IP == "" && ipv4 == "" && ipv6 == "" && req.Addr.IsValid() {
		addr := req.Addr.Unmap()
		if addr.Is4() {
			ipv4 = addr.String()
		} else if addr.Is6() {
			ipv6 = addr.String()
		}
	}
	return &trunker.AnnounceRequest{
		InfoHash:   req.InfoHash,
		PeerId:     req.PeerID,
		Ip:         req.IP,
		Port:       int32(req.Port),
		Ipv4:       ipv4,
		Ipv6:       ipv6,
		ClientIp:   req.ClientIP,
		Uploaded:   req.Uploaded,
		Downloaded: req.Downloaded,
		Left:       req.Left,
		NumWant:    int64(req.NumWant),
		Type:       trunker.PeerType(req.Type),
		Compact:    req.Compact == 1,
		Source:     trunker.Source(req.Source),
		Event:      trunker.PeerEvent(req.ResolvedEvent()),
		Offers: gslice.Map(req.Offers, func(o *model.Offer) *trunker.Offer {
			return &trunker.Offer{
				OfferId: o.OfferID,
				Offer: &trunker.OfferDetail{
					Type: o.Offer.Type,
					Sdp:  o.Offer.SDP,
				},
			}
		}),
	}
}

func PeerIDLToCommon(p *trunker.Peer) common.Peer {
	if p == nil {
		return common.Peer{}
	}
	addr := common.AddrFromRawIPs(p.Ip, p.Ipv4, p.Ipv6, p.ClientIp, common.UseAnnounceIP())
	return common.NewPeer(
		common.ToPeerKey(p.Id),
		addr,
		uint16(p.Port),
		p.Left == 0,
		common.PeerEvent(p.Event),
		model.Source(p.Source),
		uint32(p.LastSeen),
	)
}

func PeerIDLToDetail(p *trunker.Peer) common.PeerDetail {
	if p == nil {
		return common.PeerDetail{}
	}
	var ua string
	if !common.DisableSaveUA() {
		ua = p.UserAgent
	}
	return common.PeerDetail{
		Peer:      PeerIDLToCommon(p),
		UserAgent: ua,
	}
}

func PeerCommonToIDL(p common.Peer) *trunker.Peer {
	ip := p.GetIP()
	var ipv4, ipv6 []byte
	if p.HasValidAddr() {
		if p.IsIPv6() {
			ipv6 = ip
		} else {
			ipv4 = ip
		}
	}
	return &trunker.Peer{
		Ip:       ip,
		Ipv4:     ipv4,
		Ipv6:     ipv6,
		ClientIp: ip,
		LastSeen: int64(p.LastSeen),
		Id:       p.IDString(),
		Port:     int32(p.Port()),
		Left:     int64(p.LeftForScrape()),
		Type:     trunker.PeerType_Bittorrent,
		Event:    trunker.PeerEvent(p.Event),
		Source:   trunker.Source(p.Source),
	}
}

func PeerDetailToIDL(p common.PeerDetail) *trunker.Peer {
	res := PeerCommonToIDL(p.Peer)
	res.UserAgent = p.UserAgent
	return res
}
