package websocket

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func waitForWSScrape(t *testing.T, m *manager, infoHash string, want model.ScrapeFile) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(time.Second)
	var got *model.ScrapeFile
	for time.Now().Before(deadline) {
		var err error
		got, err = m.Scrape(ctx, infoHash)
		require.NoError(t, err)
		if *got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	assert.Equal(t, want, *got)
}

func TestWSScrape_IncrementalCounters(t *testing.T) {
	ctx := context.Background()
	m := newManager()
	ih := "ws-infohash-00000001"

	// Missing infoHash
	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{}, *got)

	// First peer (uploaded=0 => left=0 due to existing websocket/local.go mapping)
	conn1 := model.NewConn(nil)
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "ws-peer-000000000001",
			ClientIP: net.ParseIP("1.2.3.4"),
			Port:     6881,
			Uploaded: 0,
			Left:     0,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeWebtorrent,
		},
		Conn:   conn1,
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 0, Downloaded: 1, Seeder: 1}, *got)

	// Second peer (uploaded=100 => left=100 in websocket/local.go, i.e., incomplete)
	conn2 := model.NewConn(nil)
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "ws-peer-000000000002",
			ClientIP: net.ParseIP("1.2.3.5"),
			Port:     6881,
			Uploaded: 100,
			Left:     100,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeWebtorrent,
		},
		Conn:   conn2,
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	waitForWSScrape(t, m, ih, model.ScrapeFile{Complete: 1, Incomplete: 1, Downloaded: 1, Seeder: 1})

	// Update second peer to completed/seeder (uploaded=0 => left=0)
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "ws-peer-000000000002",
			ClientIP: net.ParseIP("1.2.3.5"),
			Port:     6881,
			Uploaded: 0,
			Left:     0,
			Event:    "completed",
			NumWant:  10,
			Type:     model.PeerTypeWebtorrent,
		},
		Conn:   conn2,
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	waitForWSScrape(t, m, ih, model.ScrapeFile{Complete: 2, Incomplete: 0, Downloaded: 2, Seeder: 2})

	// Remove peer via root.delete (avoid calling conn.Close() on nil *websocket.Conn)
	root, ok := m.infoHashMap.Load(ih)
	require.True(t, ok)
	assert.True(t, root.delete("ws-peer-000000000001"))
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 0, Downloaded: 1, Seeder: 1}, *got)

	// Verify loadAndDelete decrements and returns removed peer
	removed, ok := root.loadAndDelete("ws-peer-000000000002")
	assert.True(t, ok)
	assert.Equal(t, common.PeerEvent_Completed, removed.Event)
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{}, *got)
}
