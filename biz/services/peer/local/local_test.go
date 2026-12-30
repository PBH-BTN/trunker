package local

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

func TestHandleAnnouncePeer_RandomSampling(t *testing.T) {
	setupTestConfig(600, 500)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "rrrrrrrrrrrrrrrrrrrr"
	now := time.Now()

	for i := 0; i < 100; i++ {
		m.DirectStore(ih, makePeer(fmt.Sprintf("rand-peer-%010d", i), "5.5.5.5", 100, common.PeerEvent_Started, now))
	}

	seenFirst := make(map[common.PeerKey]struct{})
	for i := 0; i < 30; i++ {
		resp, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: ih,
				PeerID:   "requester-0000000001",
				IP:       "127.0.0.1",
				ClientIP: net.ParseIP("127.0.0.1"),
				Port:     6881,
				Left:     100,
				Event:    "started",
				NumWant:  10,
				Type:     model.PeerTypeBittorrent,
			},
			Source: model.SourceHTTP,
		})
		require.NoError(t, err)
		require.Len(t, resp, 10)
		seenFirst[resp[0].ID] = struct{}{}
	}
	assert.Greater(t, len(seenFirst), 1, "expected random start offset to return varying peer subsets")
}

func TestManager_ConcurrentStress(t *testing.T) {
	setupTestConfig(1, 64)
	ctx := context.Background()
	m := NewLocalManger()
	ihs := []string{
		"stress-ih-0000000001",
		"stress-ih-0000000002",
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ih := ihs[i%len(ihs)]
				pid := fmt.Sprintf("p-%02d-%015d", gid, i%32)
				event := "started"
				left := int64(100)
				if i%5 == 0 {
					event = "completed"
					left = 0
				} else if i%7 == 0 {
					event = "stopped"
				}
				_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
					HttpAnnounceRequest: model.HttpAnnounceRequest{
						InfoHash: ih,
						PeerID:   pid,
						IP:       "8.8.4.4",
						ClientIP: net.ParseIP("8.8.4.4"),
						Port:     6881 + (i % 100),
						Left:     left,
						Event:    event,
						NumWant:  15,
						Type:     model.PeerTypeBittorrent,
					},
					Source: model.SourceHTTP,
				})
				if err != nil {
					t.Errorf("HandleAnnouncePeer error: %v", err)
					return
				}
				if i%4 == 0 {
					if _, err := m.Scrape(ctx, ih); err != nil {
						t.Errorf("Scrape error: %v", err)
						return
					}
				}
				if i%10 == 0 {
					_, _ = m.GetPeers(ctx, ih)
					_ = m.GetStatistic(ctx)
				}
				if i%40 == 0 {
					m.Clean()
				}
				if i%90 == 0 {
					_ = m.DeleteInfoHash(ctx, ih)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestHandleAnnouncePeer_DisableSaveUA(t *testing.T) {
	setupTestConfig(60, 100)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "uuuuuuuuuuuuuuuuuuuu"
	pid := "ua-peer-000000000001"

	// Default (DisableSaveUA = false): UA is saved
	req := &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash:  ih,
			PeerID:    pid,
			IP:        "8.8.8.8",
			ClientIP:  net.ParseIP("8.8.8.8"),
			UserAgent: "qBittorrent/5.0.0",
			Port:      6881,
			Left:      100,
			Event:     "started",
			NumWant:   10,
			Type:      model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	}
	_, err := m.HandleAnnouncePeer(ctx, req)
	require.NoError(t, err)
	peers, err := m.GetPeers(ctx, ih)
	require.NoError(t, err)
	require.Len(t, peers, 1)
	assert.Equal(t, "qBittorrent/5.0.0", peers[0].UserAgent)

	// Enable DisableSaveUA: update clears UA, Clean releases root.uas, and new peer keeps root.uas == nil
	m2 := NewLocalManger()
	setDisableSaveUA(true)
	t.Cleanup(func() { setDisableSaveUA(false) })

	// Update existing peer with non-connectable IP clears UA handle
	reqNonConn := *req
	reqNonConn.IP = "127.0.0.1"
	reqNonConn.ClientIP = net.ParseIP("127.0.0.1")
	_, err = m.HandleAnnouncePeer(ctx, &reqNonConn)
	require.NoError(t, err)
	peers, err = m.GetPeers(ctx, ih)
	require.NoError(t, err)
	require.Len(t, peers, 1)
	assert.Equal(t, "", peers[0].UserAgent)

	m.Clean()
	root1, ok := m.getRoot(common.ToInfoHash(ih))
	require.True(t, ok)
	root1.mu.Lock()
	assert.Nil(t, root1.uas)
	root1.mu.Unlock()

	// New peer with DisableSaveUA = true keeps root.uas == nil
	_, err = m2.HandleAnnouncePeer(ctx, req)
	require.NoError(t, err)
	peers2, err := m2.GetPeers(ctx, ih)
	require.NoError(t, err)
	require.Len(t, peers2, 1)
	assert.Equal(t, "", peers2[0].UserAgent)
	root2, ok := m2.getRoot(common.ToInfoHash(ih))
	require.True(t, ok)
	root2.mu.Lock()
	assert.Nil(t, root2.uas)
	root2.mu.Unlock()
}

func TestHandleAnnouncePeer_UDPNoUAAlloc(t *testing.T) {
	setupTestConfig(600, 100)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "udp-only-00000000001"
	_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "udp-peer-00000000001",
			IP:       "8.8.8.8",
			ClientIP: net.ParseIP("8.8.8.8"),
			Port:     6881,
			Left:     100,
			Event:    "started",
			NumWant:  10,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceUDP,
	})
	require.NoError(t, err)
	root, ok := m.getRoot(common.ToInfoHash(ih))
	require.True(t, ok)
	root.mu.Lock()
	assert.Nil(t, root.uas)
	root.mu.Unlock()
}

func TestHandleAnnouncePeer_HighCardinalityRandomUA(t *testing.T) {
	setupTestConfig(60, 1000)
	ctx := context.Background()
	m := NewLocalManger()
	const swarms = 70
	const peersPerSwarm = 1000 // 70,000 distinct UAs (> 65,535)
	oldTime := uint32(time.Now().Add(-2 * time.Minute).Unix())

	for s := 0; s < swarms; s++ {
		ih := fmt.Sprintf("rand-ih-%012d", s)
		for p := 0; p < peersPerSwarm; p++ {
			id := fmt.Sprintf("rp-%03d-%013d", s, p)
			ua := fmt.Sprintf("RandUA/%d/%d", s, p)
			peer := makePeer(id, "8.8.8.8", 100, common.PeerEvent_Started, time.Unix(int64(oldTime), 0))
			m.DirectStoreWithUA(ih, peer, ua)
		}
	}

	// Verify all 70,000 distinct UAs are accurately stored with no cap truncation.
	for s := 0; s < swarms; s++ {
		ih := fmt.Sprintf("rand-ih-%012d", s)
		details, err := m.GetPeers(ctx, ih)
		require.NoError(t, err)
		require.Len(t, details, peersPerSwarm)
		for _, d := range details {
			var gs, gp int
			_, err := fmt.Sscanf(d.IDString(), "rp-%03d-%013d", &gs, &gp)
			require.NoError(t, err)
			require.Equal(t, fmt.Sprintf("RandUA/%d/%d", gs, gp), d.UserAgent)
		}
	}

	// Expire and clean: verify root.uas is released and empty roots are deleted.
	m.mu.RLock()
	for _, r := range m.infoHashMap {
		r.mu.Lock()
		r.lastClean = int64(oldTime)
		r.mu.Unlock()
	}
	m.mu.RUnlock()

	cleaned := m.Clean()
	assert.Equal(t, int64(swarms*peersPerSwarm), cleaned)
	stat := m.GetStatistic(ctx)
	assert.Equal(t, uint64(0), stat.TotalTorrents)
	assert.Equal(t, uint64(0), stat.TotalPeers)
}

func setDisableSaveUA(v bool) {
	if config.AppConfig != nil {
		config.AppConfig.Tracker.DisableSaveUA = v
	}
}

func BenchmarkHandleAnnouncePeer(b *testing.B) {
	setupTestConfig(3600, 2000)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "dddddddddddddddddddd"
	now := time.Now()

	for i := 0; i < 1000; i++ {
		m.DirectStore(ih, makePeer(fmt.Sprintf("bench-peer-%09d", i), "4.4.4.4", 100, common.PeerEvent_Started, now))
	}

	req := &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: ih,
			PeerID:   "bench-peer-000000001",
			IP:       "4.4.4.4",
			ClientIP: net.ParseIP("4.4.4.4"),
			Port:     6881,
			Left:     100,
			Event:    "started",
			NumWant:  50,
			Type:     model.PeerTypeBittorrent,
		},
		Source: model.SourceHTTP,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := m.HandleAnnouncePeer(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}

func TestManager_CleanDetachedRootRetry(t *testing.T) {
	setupTestConfig(600, 1000)
	ctx := context.Background()
	m := NewLocalManger()
	ih := "detach-ih-0000000001"
	now := time.Now()

	// Directly confirm deleted roots reject tryStore and tryAnnounce.
	m.DirectStore(ih, makePeer("detach-seed-00000001", "8.8.8.8", 100, common.PeerEvent_Started, now))
	oldRoot, ok := m.getRoot(common.ToInfoHash(ih))
	require.True(t, ok)
	require.NoError(t, m.DeleteInfoHash(ctx, ih))
	assert.False(t, oldRoot.tryStore(makePeer("detach-miss-00000002", "8.8.8.8", 100, common.PeerEvent_Started, now), common.UAHandle{}))
	resp, ok := oldRoot.tryAnnounce(makePeer("detach-miss-00000003", "8.8.8.8", 100, common.PeerEvent_Started, now), common.UAHandle{}, 10, 100, 0)
	assert.Nil(t, resp)
	assert.False(t, ok)

	// Tight concurrent Clean + HandleAnnouncePeer + DirectStoreWithUA must not strand peers on detached roots.
	stopClean := make(chan struct{})
	var cleanWG sync.WaitGroup
	cleanWG.Add(1)
	go func() {
		defer cleanWG.Done()
		for {
			select {
			case <-stopClean:
				return
			default:
				m.Clean()
			}
		}
	}()

	const writers = 4
	const perWriter = 50
	expected := make(map[string]struct{}, writers*perWriter*2)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				targetIH := fmt.Sprintf("retry-ih-%02d-%08d", wid, i%5)
				annPID := fmt.Sprintf("ann-%02d-%013d", wid, i)
				storePID := fmt.Sprintf("str-%02d-%013d", wid, i)
				_, err := m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
					HttpAnnounceRequest: model.HttpAnnounceRequest{
						InfoHash: targetIH,
						PeerID:   annPID,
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
				if err != nil {
					t.Errorf("HandleAnnouncePeer error: %v", err)
					return
				}
				m.DirectStoreWithUA(targetIH, makePeer(storePID, "8.8.4.4", 100, common.PeerEvent_Started, now), "TestUA/1.0")
				mu.Lock()
				expected[targetIH+"|"+annPID] = struct{}{}
				expected[targetIH+"|"+storePID] = struct{}{}
				mu.Unlock()
				// Force an empty root candidate to be scanned quickly by Clean().
				if root, ok := m.getRoot(common.ToInfoHash(targetIH)); ok {
					root.mu.Lock()
					root.lastClean = 0
					root.mu.Unlock()
				}
			}
		}(w)
	}
	wg.Wait()
	close(stopClean)
	cleanWG.Wait()

	for key := range expected {
		targetIH := key[:20]
		pid := key[21:]
		peers, err := m.GetPeers(ctx, targetIH)
		require.NoError(t, err)
		found := false
		for _, p := range peers {
			if p.IDString() == pid {
				found = true
				break
			}
		}
		assert.True(t, found, "peer %s missing from info_hash %s", pid, targetIH)
	}
}

func TestManager_RejectInvalidKeyLengths(t *testing.T) {
	setupTestConfig(600, 100)
	ctx := context.Background()
	m := NewLocalManger()
	validIH := "valid-ih-00000000001"
	validPID := "valid-pid-0000000001"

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

	for _, badPID := range []string{"", "short", validPID + "x"} {
		_, err = m.HandleAnnouncePeer(ctx, &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: validIH,
				PeerID:   badPID,
				IP:       "8.8.8.8",
				ClientIP: net.ParseIP("8.8.8.8"),
				Port:     6881,
				Left:     100,
				Event:    "stopped",
				NumWant:  10,
				Type:     model.PeerTypeBittorrent,
			},
			Source: model.SourceHTTP,
		})
		assert.ErrorIs(t, err, common.ErrInvalidPeerID)
		assert.ErrorIs(t, m.BanPeer(ctx, badPID), common.ErrInvalidPeerID)
	}

	// Ensure invalid-length mutations did not affect the existing valid swarm or peer.
	peers, err := m.GetPeers(ctx, validIH)
	require.NoError(t, err)
	require.Len(t, peers, 1)
	assert.Equal(t, validPID, peers[0].IDString())
}
