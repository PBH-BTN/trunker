package mux_local

import (
	"context"
	"net"
	"testing"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMuxLocalManager_RejectInvalidKeyLengths(t *testing.T) {
	t.Chdir(t.TempDir())

	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })
	cfg := &config.Config{}
	cfg.Tracker.TTL = 600
	cfg.Tracker.Memory.MaxPeersPerTorrent = 100
	config.AppConfig = cfg

	ctx := context.Background()
	m := NewMuxLocalManager(1)
	validIH := "mux-ih-0000000000001"
	validPID := "mux-pid-000000000001"

	_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: validIH,
			PeerID:   validPID,
			IP:       "8.8.8.8",
			ClientIP: net.ParseIP("8.8.8.8"),
			Port:     6881,
			Left:     100,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	})
	require.NoError(t, err)

	// Invalid info_hash lengths must be rejected before ban checks and shard selection.
	for _, badIH := range []string{"", "short", validIH + "x"} {
		_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: badIH,
				PeerID:   validPID,
				IP:       "8.8.8.8",
				ClientIP: net.ParseIP("8.8.8.8"),
				Port:     6881,
				Left:     100,
				Event:    "started",
				NumWant:  10,
				Type:     model.PeerTypeBittorrent,
			},
			Source: model.SourceHTTP,
		})
		assert.ErrorIs(t, err, common.ErrInvalidInfoHash)

		_, err = m.Scrape(ctx, badIH)
		assert.ErrorIs(t, err, common.ErrInvalidInfoHash)

		_, err = m.GetPeers(ctx, badIH)
		assert.ErrorIs(t, err, common.ErrInvalidInfoHash)

		assert.ErrorIs(t, m.DeleteInfoHash(ctx, badIH), common.ErrInvalidInfoHash)
		assert.ErrorIs(t, m.BanInfoHash(ctx, badIH), common.ErrInvalidInfoHash)
	}

	// Single-shard swarm for validIH must remain intact after DeleteInfoHash(validIH+"x").
	peers, err := m.GetPeers(ctx, validIH)
	require.NoError(t, err)
	require.Len(t, peers, 1)
	assert.Equal(t, validPID, peers[0].IDString())

	// Ban validPID and verify validPID+"x" is rejected with ErrInvalidPeerID.
	require.NoError(t, m.BanPeer(ctx, validPID))
	assert.ErrorIs(t, m.BanPeer(ctx, validPID+"x"), common.ErrInvalidPeerID)
	assert.ErrorIs(t, m.BanPeer(ctx, "short"), common.ErrInvalidPeerID)

	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: validIH,
			PeerID:   validPID + "x",
			IP:       "8.8.8.8",
			ClientIP: net.ParseIP("8.8.8.8"),
			Port:     6881,
			Left:     100,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	})
	assert.ErrorIs(t, err, common.ErrInvalidPeerID)

	// Valid banned peer still fails with banned error.
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: validIH,
			PeerID:   validPID,
			IP:       "8.8.8.8",
			ClientIP: net.ParseIP("8.8.8.8"),
			Port:     6881,
			Left:     100,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	})
	assert.EqualError(t, err, "banned peer_id")
}
