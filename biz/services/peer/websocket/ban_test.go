package websocket

import (
	"context"
	"net"
	"testing"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/mux_local/ban"
	"github.com/stretchr/testify/require"
)

func TestWSSharedBanManager(t *testing.T) {
	banMgr, err := ban.NewBanManagerInDir(t.TempDir(), "")
	require.NoError(t, err)
	defer func() { _ = banMgr.Close() }()

	ws := NewWSMuxLocalManagerWithBan(2, banMgr)
	ctx := context.Background()

	ih := "11111111111111111111"
	pid := "22222222222222222222"
	clientIP := net.IPv4(203, 0, 113, 55).To4()

	// Unbanned request succeeds.
	_, err = ws.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   pid,
			ClientIP: clientIP,
			Port:     6881,
		},
		PeerEvent: model.PeerEventStarted,
		Source:    model.SourceWS,
	})
	require.NoError(t, err)

	// Runtime ban via shared ban.Manager takes effect immediately on WebSocket.
	require.NoError(t, banMgr.AddBan(ban.BanTypeInfoHash, ih))
	_, err = ws.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   pid,
			ClientIP: clientIP,
			Port:     6881,
		},
		PeerEvent: model.PeerEventStarted,
		Source:    model.SourceWS,
	})
	require.EqualError(t, err, "banned info_hash")

	banMgr.Clear(ban.BanTypeInfoHash)
	require.NoError(t, banMgr.AddBan(ban.BanTypePeerId, pid))
	_, err = ws.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   pid,
			ClientIP: clientIP,
			Port:     6881,
		},
		PeerEvent: model.PeerEventStarted,
		Source:    model.SourceWS,
	})
	require.EqualError(t, err, "banned peer_id")

	banMgr.Clear(ban.BanTypePeerId)
	require.NoError(t, banMgr.AddIPBan("203.0.113.55"))
	_, err = ws.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   pid,
			ClientIP: clientIP,
			Port:     6881,
		},
		PeerEvent: model.PeerEventStarted,
		Source:    model.SourceWS,
	})
	require.EqualError(t, err, "banned ip")
}
