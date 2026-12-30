package websocket

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWSScrape_IncrementalCounters(t *testing.T) {
	ctx := context.Background()
	m := newManager()
	ih := "ws-infohash-00000001"

	// Missing infoHash
	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{}, *got)

	// First peer (left=0 => seeder)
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

	// Second peer (left=100 => incomplete)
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
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 1, Downloaded: 1, Seeder: 1}, *got)

	// Update second peer to completed/seeder (left=0)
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
	got, err = m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 2, Incomplete: 0, Downloaded: 2, Seeder: 2}, *got)

	// Remove peer via root.delete (avoid calling conn.Close() on nil *websocket.Conn)
	root, ok := m.getRoot(ih)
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

func TestWS_DisableSaveUA(t *testing.T) {
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })

	cfg := &config.Config{}
	cfg.Tracker.DisableSaveUA = false
	config.AppConfig = cfg

	ctx := context.Background()
	m := newManager()
	ih := "ws-ua-infohash-00001"
	pid := "ws-ua-peer-000000001"
	conn := model.NewConn(nil)

	_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash:  ih,
			PeerID:    pid,
			ClientIP:  net.ParseIP("1.2.3.4"),
			UserAgent: "WebTorrent/2.0",
			Port:      6881,
			Left:      10,
			Event:     "started",
			NumWant:   10,
			Type:      model.PeerTypeWebtorrent,
		},
		Conn:   conn,
		Source: model.SourceWS,
	})
	require.NoError(t, err)

	root, ok := m.getRoot(ih)
	require.True(t, ok)
	root.mu.Lock()
	p := root.peers[pid]
	root.mu.Unlock()
	require.NotNil(t, p)
	assert.Equal(t, "WebTorrent/2.0", p.UserAgent())

	// Enable DisableSaveUA: update clears UAID and new peer does not save UA
	cfg.Tracker.DisableSaveUA = true
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash:  ih,
			PeerID:    pid,
			ClientIP:  net.ParseIP("1.2.3.4"),
			UserAgent: "WebTorrent/2.0",
			Port:      6881,
			Left:      10,
			Event:     "started",
			NumWant:   10,
			Type:      model.PeerTypeWebtorrent,
		},
		Conn:   conn,
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	root.mu.Lock()
	assert.Equal(t, "", root.peers[pid].UserAgent())
	root.mu.Unlock()

	pid2 := "ws-ua-peer-000000002"
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash:  ih,
			PeerID:    pid2,
			ClientIP:  net.ParseIP("1.2.3.5"),
			UserAgent: "WebTorrent/3.0",
			Port:      6881,
			Left:      10,
			Event:     "started",
			NumWant:   10,
			Type:      model.PeerTypeWebtorrent,
		},
		Conn:   model.NewConn(nil),
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	root.mu.Lock()
	assert.Equal(t, "", root.peers[pid2].UserAgent())
	root.mu.Unlock()
}

func TestWS_CleanExpiredAndEmptyRoots(t *testing.T) {
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TTL: 60},
	}

	ctx := context.Background()
	m := newManager()

	// Stopped announce on unknown infoHash must not create a ghost root.
	ghostIH := "ws-ghost-00000000001"
	_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ghostIH,
			PeerID:   "ws-ghost-peer-000001",
			ClientIP: net.ParseIP("1.2.3.4"),
			Port:     6881,
			Event:    "stopped",
			Type:     model.PeerTypeWebtorrent,
		},
		Conn:   model.NewConn(nil),
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	_, exists := m.getRoot(ghostIH)
	assert.False(t, exists)

	// Populate swarm with expired peer, disconnected peer, and active peer.
	ih := "ws-clean-00000000001"
	connExp := model.NewConn(nil)
	connDisc := model.NewConn(nil)
	connAct := model.NewConn(nil)
	announce := func(pid string, left int64, conn *model.Conn) {
		_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: ih,
				PeerID:   pid,
				ClientIP: net.ParseIP("1.2.3.4"),
				Port:     6881,
				Left:     left,
				Event:    "started",
				NumWant:  10,
				Type:     model.PeerTypeWebtorrent,
			},
			Conn:   conn,
			Source: model.SourceWS,
		})
		require.NoError(t, err)
	}
	announce("ws-clean-exp-0000001", 0, connExp)
	announce("ws-clean-disc-000002", 100, connDisc)
	announce("ws-clean-act-0000003", 0, connAct)

	old := time.Now().Add(-5 * time.Minute).Unix()
	root, ok := m.getRoot(ih)
	require.True(t, ok)
	root.mu.Lock()
	root.peers["ws-clean-exp-0000001"].LastSeen = uint32(old)
	root.peers["ws-clean-disc-000002"].ClearConn()
	root.lastClean = old
	root.mu.Unlock()

	cleaned := m.Clean()
	assert.Equal(t, int64(2), cleaned)

	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 0, Downloaded: 1, Seeder: 1}, *got)
	_, exists = m.getRoot(ih)
	assert.True(t, exists)

	// Closing the last active peer triggers CloseCallback and removes the empty root.
	require.NoError(t, connAct.Close())
	_, exists = m.getRoot(ih)
	assert.False(t, exists)

	// Populate another swarm with only an expired peer and confirm Clean() removes the empty root.
	ih2 := "ws-clean-00000000002"
	_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih2,
			PeerID:   "ws-clean-only-000001",
			ClientIP: net.ParseIP("1.2.3.4"),
			Port:     6881,
			Left:     100,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeWebtorrent,
		},
		Conn:   model.NewConn(nil),
		Source: model.SourceWS,
	})
	require.NoError(t, err)
	root2, ok := m.getRoot(ih2)
	require.True(t, ok)
	root2.mu.Lock()
	root2.peers["ws-clean-only-000001"].LastSeen = uint32(old)
	root2.lastClean = old
	root2.mu.Unlock()

	assert.Equal(t, int64(1), m.Clean())
	_, exists = m.getRoot(ih2)
	assert.False(t, exists)
}

func TestWS_ConcurrentAnnounceCleanClose(t *testing.T) {
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TTL: 0},
	}

	ctx := context.Background()
	m := newManager()
	ihs := []string{"ws-race-ih-000000001", "ws-race-ih-000000002"}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				ih := ihs[i%len(ihs)]
				pid := fmt.Sprintf("ws-race-%02d-%09d", gid, i%16)
				conn := model.NewConn(nil)
				event := "started"
				left := int64(50)
				if i%5 == 0 {
					event = "stopped"
				} else if i%3 == 0 {
					event = "completed"
					left = 0
				}
				_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
					HttpAnnounceRequest: model.HttpAnnounceRequest{
						InfoHash: ih,
						PeerID:   pid,
						ClientIP: net.ParseIP("1.2.3.4"),
						Port:     6881,
						Left:     left,
						Event:    event,
						NumWant:  10,
						Type:     model.PeerTypeWebtorrent,
					},
					Conn:   conn,
					Source: model.SourceWS,
				})
				if err != nil {
					t.Errorf("HandleAnnouncePeer error: %v", err)
					return
				}
				_, _ = m.Scrape(ctx, ih)
				if i%4 == 0 {
					_ = conn.Close()
				}
				if i%7 == 0 {
					m.Clean()
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestWS_CleanRespectsJitterGrace(t *testing.T) {
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TTL: 60},
	}

	ctx := context.Background()
	m := newManager()
	ih := "ws-jitter-0000000001"
	keepPID := "ws-jitter-keep-00001"
	dropPID := "ws-jitter-drop-00002"
	keepConn := model.NewConn(nil)
	dropConn := model.NewConn(nil)

	for _, entry := range []struct {
		pid  string
		conn *model.Conn
	}{
		{keepPID, keepConn},
		{dropPID, dropConn},
	} {
		_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: ih,
				PeerID:   entry.pid,
				ClientIP: net.ParseIP("1.2.3.4"),
				Port:     6881,
				Left:     100,
				Event:    "started",
				NumWant:  10,
				Type:     model.PeerTypeWebtorrent,
			},
			Conn:   entry.conn,
			Source: model.SourceWS,
		})
		require.NoError(t, err)
	}

	now := time.Now().Unix()
	root, ok := m.getRoot(ih)
	require.True(t, ok)
	root.mu.Lock()
	root.peers[keepPID].LastSeen = uint32(now - 60 - 100)
	root.peers[dropPID].LastSeen = uint32(now - 60 - 121)
	root.lastClean = now - 60
	root.mu.Unlock()

	cleaned := m.Clean()
	assert.Equal(t, int64(1), cleaned)
	assert.False(t, keepConn.IsClosed())
	assert.True(t, dropConn.IsClosed())

	root.mu.Lock()
	_, keepExists := root.peers[keepPID]
	_, dropExists := root.peers[dropPID]
	root.mu.Unlock()
	assert.True(t, keepExists)
	assert.False(t, dropExists)
}

func TestWS_SharedConnIndependentSwarmExpiry(t *testing.T) {
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TTL: 60},
	}

	ctx := context.Background()
	m := newManager()
	ihA := "ws-shared-a-00000001"
	ihB := "ws-shared-b-00000002"
	pid := "ws-shared-peer-00001"
	conn := model.NewConn(nil)

	announce := func(ih, event string) {
		_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: ih,
				PeerID:   pid,
				ClientIP: net.ParseIP("1.2.3.4"),
				Port:     6881,
				Left:     0,
				Event:    event,
				NumWant:  10,
				Type:     model.PeerTypeWebtorrent,
			},
			Conn:   conn,
			Source: model.SourceWS,
		})
		require.NoError(t, err)
	}

	announce(ihA, "started")
	announce(ihB, "started")

	// Expire only swarm A; swarm B and the shared connection must stay active.
	old := time.Now().Add(-5 * time.Minute).Unix()
	rootA, ok := m.getRoot(ihA)
	require.True(t, ok)
	rootA.mu.Lock()
	rootA.peers[pid].LastSeen = uint32(old)
	rootA.lastClean = old
	rootA.mu.Unlock()

	assert.Equal(t, int64(1), m.Clean())
	_, existsA := m.getRoot(ihA)
	assert.False(t, existsA)
	assert.False(t, conn.IsClosed())

	rootB, existsB := m.getRoot(ihB)
	require.True(t, existsB)
	rootB.mu.Lock()
	peerB := rootB.peers[pid]
	rootB.mu.Unlock()
	require.NotNil(t, peerB)
	assert.Same(t, conn, peerB.GetConn())

	// Stopping the final swarm membership closes the now-unused connection.
	announce(ihB, "stopped")
	_, existsB = m.getRoot(ihB)
	assert.False(t, existsB)
	assert.True(t, conn.IsClosed())

	// Closing a shared connection removes memberships from both swarms.
	conn2 := model.NewConn(nil)
	conn = conn2
	announce(ihA, "started")
	announce(ihB, "started")
	require.NoError(t, conn2.Close())
	_, existsA = m.getRoot(ihA)
	_, existsB = m.getRoot(ihB)
	assert.False(t, existsA)
	assert.False(t, existsB)
}

func TestWS_OldConnCloseDoesNotDeleteReconnectedPeer(t *testing.T) {
	ctx := context.Background()
	m := newManager()
	ih := "ws-reconn-0000000001"
	pid := "ws-reconn-peer-00001"
	conn1 := model.NewConn(nil)
	conn2 := model.NewConn(nil)

	announce := func(c *model.Conn) {
		_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: ih,
				PeerID:   pid,
				ClientIP: net.ParseIP("1.2.3.4"),
				Port:     6881,
				Left:     0,
				Event:    "started",
				NumWant:  10,
				Type:     model.PeerTypeWebtorrent,
			},
			Conn:   c,
			Source: model.SourceWS,
		})
		require.NoError(t, err)
	}

	announce(conn1)
	announce(conn2)

	root, ok := m.getRoot(ih)
	require.True(t, ok)

	// Simulate a stale callback firing directly against conn1.
	removed, deleted := root.loadAndDeleteIfConn(pid, conn1)
	assert.Nil(t, removed)
	assert.False(t, deleted)

	// Closing conn1 must leave conn2's peer and scrape state intact.
	require.NoError(t, conn1.Close())
	root.mu.Lock()
	p := root.peers[pid]
	root.mu.Unlock()
	require.NotNil(t, p)
	assert.Same(t, conn2, p.GetConn())
	got, err := m.Scrape(ctx, ih)
	require.NoError(t, err)
	assert.Equal(t, model.ScrapeFile{Complete: 1, Incomplete: 0, Downloaded: 1, Seeder: 1}, *got)
}

func TestWS_PeerClearConnIf(t *testing.T) {
	conn1 := model.NewConn(nil)
	conn2 := model.NewConn(nil)
	p := &Peer{}
	p.SetConn(conn1)
	p.SetConn(conn2)

	assert.False(t, p.ClearConnIf(conn1))
	assert.Same(t, conn2, p.GetConn())
	assert.True(t, p.ClearConnIf(conn2))
	assert.Nil(t, p.GetConn())
}

func TestWS_ConcurrentSharedConnRace(t *testing.T) {
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TTL: 0},
	}

	ctx := context.Background()
	m := newManager()
	ihs := []string{
		"ws-shrace-ih-0000001",
		"ws-shrace-ih-0000002",
		"ws-shrace-ih-0000003",
	}
	conns := make([]*model.Conn, 4)
	for i := range conns {
		conns[i] = model.NewConn(nil)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 120; i++ {
				ih := ihs[(gid+i)%len(ihs)]
				pid := fmt.Sprintf("ws-sh-%02d-%011d", gid%4, i%4)
				conn := conns[(gid+i)%len(conns)]
				event := "started"
				if i%6 == 0 {
					event = "stopped"
				} else if i%4 == 0 {
					event = "completed"
				}
				_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
					HttpAnnounceRequest: model.HttpAnnounceRequest{
						InfoHash: ih,
						PeerID:   pid,
						ClientIP: net.ParseIP("1.2.3.4"),
						Port:     6881,
						Left:     int64(i % 2),
						Event:    event,
						NumWant:  10,
						Type:     model.PeerTypeWebtorrent,
					},
					Conn:   conn,
					Source: model.SourceWS,
				})
				if err != nil {
					t.Errorf("HandleAnnouncePeer error: %v", err)
					return
				}
				_, _ = m.Scrape(ctx, ih)
				if i%9 == 0 {
					m.Clean()
				}
				if i%30 == 0 {
					_ = conn.Close()
				}
			}
		}(g)
	}
	wg.Wait()
}
