package rpc

import (
	"context"
	"errors"

	"github.com/PBH-BTN/trunker/biz/services/peer"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/kitex_gen/pbh/btn/trunker"
	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/PBH-BTN/trunker/utils/bittorrent"
	"github.com/bytedance/gg/gslice"
	"github.com/bytedance/gopkg/util/gopool"
)

// TrunkerServiceImpl implements the last service interface defined in the IDL.
type TrunkerServiceImpl struct {
	manager peer.PeerManager
}

var _ trunker.TrunkerService = (*TrunkerServiceImpl)(nil)

func newTrunkerServiceImpl() *TrunkerServiceImpl {
	return &TrunkerServiceImpl{manager: peer.GetPeerManager()}
}

// Announce implements the TrunkerServiceImpl interface.
func (s *TrunkerServiceImpl) Announce(ctx context.Context, request *trunker.AnnounceRequest) (*trunker.AnnounceResponse, error) {
	if request == nil {
		return nil, errors.New("announce request is nil")
	}
	if _, err := common.ParseInfoHash(request.InfoHash); err != nil {
		return nil, err
	}
	if _, err := common.ParsePeerKey(request.PeerId); err != nil {
		return nil, err
	}
	resp, err := s.manager.HandleAnnouncePeer(ctx, announceRequestIDLToCommon(request))
	if err != nil {
		return nil, err
	}
	gopool.CtxGo(ctx, func() {
		metrics.EmitCounter(metrics.CounterAnnounce, 1, map[string]string{
			metrics.LabelSource: sourceToMetrics(request.Source),
			metrics.LabelClient: bittorrent.ParsePeerID(request.PeerId),
		})
	})
	return &trunker.AnnounceResponse{Peers: gslice.Map(resp, peerCommonToIDL)}, nil
}

func (s *TrunkerServiceImpl) Scrape(ctx context.Context, request *trunker.ScrapeRequest) (*trunker.ScrapeResponse, error) {
	if request == nil {
		return nil, errors.New("scrape request is nil")
	}
	resp := make(map[string]*trunker.ScrapeFile)
	for _, hash := range request.InfoHashes {
		if _, err := common.ParseInfoHash(hash); err != nil {
			return nil, err
		}
		v, err := s.manager.Scrape(ctx, hash)
		if err != nil {
			return nil, err
		}
		resp[hash] = &trunker.ScrapeFile{
			Complete:   int64(v.Complete),
			Downloaded: int64(v.Downloaded),
			Incomplete: int64(v.Incomplete),
			Seeder:     int64(v.Seeder),
		}
	}
	return &trunker.ScrapeResponse{Res: resp}, nil
}

func (s *TrunkerServiceImpl) GetStatistic(ctx context.Context, request *trunker.GetStatisticRequest) (r *trunker.GetStatisticResponse, err error) {
	resp, err := s.manager.GetStatistic(ctx)
	if err != nil {
		return nil, err
	}
	ret := &trunker.GetStatisticResponse{Info: &trunker.StatisticInfo{
		TotalPeers:    int64(resp.TotalPeers),
		TotalTorrents: int64(resp.TotalTorrents),
		Shards:        make(map[string]*trunker.StatisticInfo),
	}}
	for k, v := range resp.Shards {
		ret.Info.Shards[k] = &trunker.StatisticInfo{
			TotalPeers:    int64(v.TotalPeers),
			TotalTorrents: int64(v.TotalTorrents),
		}
	}
	return ret, nil
}

func (s *TrunkerServiceImpl) Ban(ctx context.Context, request *trunker.BanRequest) (*trunker.BanResponse, error) {
	if request == nil {
		return nil, errors.New("ban request is nil")
	}
	var err error
	switch request.Type {
	case trunker.BanType_InfoHash:
		if _, err = common.ParseInfoHash(request.Target); err != nil {
			return nil, err
		}
		err = s.manager.BanInfoHash(ctx, request.Target)
	case trunker.BanType_PeerID:
		if _, err = common.ParsePeerKey(request.Target); err != nil {
			return nil, err
		}
		err = s.manager.BanPeer(ctx, request.Target)
	default:
		err = errors.New("unknown type")
	}
	return &trunker.BanResponse{}, err
}

func (s *TrunkerServiceImpl) DeleteInfoHash(ctx context.Context, request *trunker.DeleteInfoHashRequest) (r *trunker.DeleteInfoHashResponse, err error) {
	if request == nil {
		return nil, errors.New("delete info_hash request is nil")
	}
	if _, err = common.ParseInfoHash(request.Target); err != nil {
		return nil, err
	}
	return &trunker.DeleteInfoHashResponse{}, s.manager.DeleteInfoHash(ctx, request.Target)
}

func (s *TrunkerServiceImpl) GetPeer(ctx context.Context, request *trunker.GetPeerRequest) (r *trunker.GetPeerResponse, err error) {
	if request == nil {
		return nil, errors.New("get peer request is nil")
	}
	if _, err = common.ParseInfoHash(request.InfoHash); err != nil {
		return nil, err
	}
	res, err := s.manager.GetPeers(ctx, request.InfoHash)
	if err != nil {
		return nil, err
	}
	return &trunker.GetPeerResponse{
		Peers: gslice.Map(res, peerDetailToIDL),
	}, nil
}
