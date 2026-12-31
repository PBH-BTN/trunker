package rpc

import (
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/kitex_gen/pbh/btn/trunker"
	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/bytedance/gg/gcond"
	"github.com/bytedance/gg/gslice"
)

func announceRequestIDLToCommon(req *trunker.AnnounceRequest) *model.AnnounceRequest {
	if req == nil {
		return nil
	}
	return &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash:   req.InfoHash,
			PeerID:     req.PeerId,
			IP:         req.Ip,
			Port:       int(req.Port),
			IPv4:       req.Ipv4,
			IPv6:       req.Ipv6,
			ClientIP:   req.ClientIp,
			Uploaded:   req.Uploaded,
			Downloaded: req.Downloaded,
			Left:       req.Left,
			NumWant:    int(req.NumWant),
			Type:       model.PeerType(req.Type),
			Compact:    int8(gcond.If(req.Compact, 1, 0)),
		},
		PeerEvent: model.PeerEventFromInt(int64(req.Event)),
		Source:    model.Source(req.Source),
		Offers: gslice.Map(req.Offers, func(o *trunker.Offer) *model.Offer {
			return &model.Offer{
				OfferID: o.OfferId,
				Offer: model.OfferDetail{
					Type: o.Offer.Type,
					SDP:  o.Offer.Sdp,
				},
			}
		}),
	}
}

func peerCommonToIDL(p common.Peer) *trunker.Peer {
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

func peerDetailToIDL(p common.PeerDetail) *trunker.Peer {
	res := peerCommonToIDL(p.Peer)
	res.UserAgent = p.UserAgent
	return res
}

func sourceToMetrics(s trunker.Source) metrics.AnnounceSource {
	switch s {
	case trunker.Source_HTTP:
		return metrics.SourceHTTP
	case trunker.Source_UDP:
		return metrics.SourceUDP
	case trunker.Source_WS:
		return metrics.SourceWS
	default:
		return metrics.SourceHTTP
	}
}
