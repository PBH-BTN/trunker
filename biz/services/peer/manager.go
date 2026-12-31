package peer

import (
	"context"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	muxlocal "github.com/PBH-BTN/trunker/biz/services/peer/mux_local"
	"github.com/PBH-BTN/trunker/biz/services/peer/mux_local/ban"
	"github.com/PBH-BTN/trunker/biz/services/peer/rpc"
)

type PeerManager interface {
	// HandleAnnouncePeer 处理Announce请求
	HandleAnnouncePeer(ctx context.Context, req *model.AnnounceRequest) ([]common.Peer, error)
	// Scrape 处理Scrape请求
	Scrape(ctx context.Context, infoHash string) (*model.ScrapeFile, error)
	// Clean 清理不活跃Peer
	Clean() int64
	// LoadFromPersist 从持久化存储加载数据
	LoadFromPersist()
	// StoreToPersist 保存数据到持久化存储
	StoreToPersist()

	/*	admin interface	*/
	GetStatistic(ctx context.Context) (*common.StatisticInfo, error)
	BanInfoHash(ctx context.Context, infoHash string) error
	BanPeer(ctx context.Context, peerID string) error
	ClearBanInfoHash()
	ClearBanPeer()
	GetPeers(ctx context.Context, infoHash string) ([]common.PeerDetail, error)
	DeleteInfoHash(ctx context.Context, infoHash string) error

	// IP ban management
	BanIP(ctx context.Context, ip string) error
	UnbanIP(ctx context.Context, ip string) error
	ClearBanIP() error
	GetIPFilterStats() *common.IPFilterStats
}

var manager PeerManager

func InitPeerManager() {
	switch config.AppConfig.Tracker.Mode {
	case config.RunningModeMemory:
		manager = muxlocal.NewMuxLocalManager(config.AppConfig.Tracker.Memory.Shard)
		manager.LoadFromPersist()
	case config.RunningModeRPC:
		manager = rpc.NewManager(config.AppConfig.Tracker.RPC.RemoteServer)
	default:
		panic("unknown tracker mode")
	}
}
func GetPeerManager() PeerManager {
	return manager
}

// GetBanManager returns the shared ban.Manager owned by the active PeerManager, if any.
func GetBanManager() *ban.Manager {
	if provider, ok := manager.(interface{ BanManager() *ban.Manager }); ok {
		return provider.BanManager()
	}
	return nil
}
