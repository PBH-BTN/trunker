package local

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestConfig(ttl int64, maxPeers int) {
	cfg := &config.Config{}
	cfg.Tracker.TTL = ttl
	cfg.Tracker.UseAnnounceIP = true
	cfg.Tracker.Memory.MaxPeersPerTorrent = maxPeers
	config.AppConfig = cfg
}

func makePeer(id string, ip string, left uint64, event common.PeerEvent, lastSeen time.Time) *common.Peer {
	return &common.Peer{
		ID:       id,
		IP:       net.ParseIP(ip),
		ClientIP: net.ParseIP(ip),
		Port:     6881,
		Left:     left,
		Event:    event,
		Type:     model.PeerTypeBittorrent,
		Source:   model.SourceHTTP,
		LastSeen: lastSeen,
	}
}

func waitForScrape(t *testing.T, m *Manager, infoHash string, want model.ScrapeFile) {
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

func TestScrape_IncrementalCounters(t *testing.T) {
	setupTestConfig(600, 100)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "01234567890123456789"

	// Missing infoHash
	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{}, *got)

	now := time.Now()
	// Add leecher (left > 0, started)
	m.DirectStore(ih, makePeer("peer-leecher-0000001", "1.1.1.1", 100, common.PeerEvent_Started, now))
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Incomplete: 1}, *got)

	// Add seeder (left == 0, started)
	m.DirectStore(ih, makePeer("peer-seeder--0000002", "1.1.1.2", 0, common.PeerEvent_Started, now))
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 1, Downloaded: 1, Seeder: 1}, *got)

	// Add completed event with left > 0
	m.DirectStore(ih, makePeer("peer-comp----0000003", "1.1.1.3", 50, common.PeerEvent_Completed, now))
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 2, Incomplete: 1, Downloaded: 1, Seeder: 1}, *got)

	// Add stopped peer with left == 0 via DirectStore (complete+downloaded, not seeder)
	m.DirectStore(ih, makePeer("peer-stop0---0000004", "1.1.1.4", 0, common.PeerEvent_Stopped, now))
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 3, Incomplete: 1, Downloaded: 2, Seeder: 1}, *got)

	// Overwrite peer-stop0 via DirectStore to active seeder
	m.DirectStore(ih, makePeer("peer-stop0---0000004", "1.1.1.4", 0, common.PeerEvent_Started, now))
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 3, Incomplete: 1, Downloaded: 2, Seeder: 2}, *got)

	// Transition leecher -> seeder via HandleAnnouncePeer (async update)
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "peer-leecher-0000001",
			IP:       "1.1.1.1",
			ClientIP: net.ParseIP("1.1.1.1"),
			Port:     6881,
			Left:     0,
			Event:    "completed",
			NumWant:  10,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	})
	require.NoError(t, err)
	waitForScrape(t, m, ih, model.ScrapeFile{Complete: 4, Incomplete: 0, Downloaded: 3, Seeder: 3})

	// Stop a peer via HandleAnnouncePeer
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "peer-seeder--0000002",
			IP:       "1.1.1.2",
			ClientIP: net.ParseIP("1.1.1.2"),
			Port:     6881,
			Left:     0,
			Event:    "stopped",
			NumWant:  10,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	})
	require.NoError(t, err)
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 3, Incomplete: 0, Downloaded: 2, Seeder: 2}, *got)
}

func TestScrape_CleanRemovesExpired(t *testing.T) {
	setupTestConfig(60, 100)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "aaaaaaaaaaaaaaaaaaaa"
	old := time.Now().Add(-2 * time.Minute)
	now := time.Now()

	m.DirectStore(ih, makePeer("expired-leecher-0001", "2.2.2.1", 100, common.PeerEvent_Started, old))
	m.DirectStore(ih, makePeer("expired-seeder--0002", "2.2.2.2", 0, common.PeerEvent_Started, old))
	m.DirectStore(ih, makePeer("active-seeder---0003", "2.2.2.3", 0, common.PeerEvent_Started, now))

	root, ok := m.infoHashMap.Load(ih)
	require.True(t, ok)
	root.lastClean = old

	cleaned := m.Clean()
	assert.Equal(t, int64(2), cleaned)

	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 0, Downloaded: 1, Seeder: 1}, *got)
}

func TestScrape_ThreeMapEviction(t *testing.T) {
	setupTestConfig(600, 4) // rotate threshold is 4/2 = 2
	ctx := context.Background()
	m := NewLocalManger()
	ih := "bbbbbbbbbbbbbbbbbbbb"
	now := time.Now()

	// Fill map 0 with 3 leechers
	for i := 0; i < 3; i++ {
		m.DirectStore(ih, makePeer(fmt.Sprintf("m0-peer-%012d", i), "3.3.3.1", 100, common.PeerEvent_Started, now))
	}
	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Incomplete: 3}, *got)

	// Trigger rotation from 0 -> 1 (evicts empty map 2) using non-connectable loopback IP
	nonConnReq := func(id string) *model.AnnounceRequest {
		return &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: ih,
				PeerID:   id,
				IP:       "127.0.0.1",
				ClientIP: net.ParseIP("127.0.0.1"),
				Port:     6881,
				Left:     100,
				Event:    "started",
				NumWant:  10,
				Type:     model.PeerTypeBittorrent,
			},
			Source: model.SourceHTTP,
		}
	}
	_, err = m.HandleAnnouncePeer(ctx, nonConnReq("rot-peer-00000000001"))
	require.NoError(t, err)

	// Fill map 1 with 3 seeders
	for i := 0; i < 3; i++ {
		m.DirectStore(ih, makePeer(fmt.Sprintf("m1-peer-%012d", i), "3.3.3.2", 0, common.PeerEvent_Started, now))
	}
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 3, Incomplete: 3, Downloaded: 3, Seeder: 3}, *got)

	// Trigger rotation from 1 -> 2 (evicts map 0 with the 3 leechers)
	_, err = m.HandleAnnouncePeer(ctx, nonConnReq("rot-peer-00000000002"))
	require.NoError(t, err)

	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 3, Incomplete: 0, Downloaded: 3, Seeder: 3}, *got)
}

func BenchmarkScrape(b *testing.B) {
	setupTestConfig(3600, 2000)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "cccccccccccccccccccc"
	now := time.Now()

	for i := 0; i < 1000; i++ {
		left := uint64(0)
		if i%2 == 0 {
			left = 100
		}
		m.DirectStore(ih, makePeer(fmt.Sprintf("bench-peer-%09d", i), "4.4.4.4", left, common.PeerEvent_Started, now))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := m.Scrape(ctx, ih); err != nil {
			b.Fatal(err)
		}
	}
}
