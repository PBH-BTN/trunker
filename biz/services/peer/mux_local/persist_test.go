package mux_local

import (
	"crypto/rand"
	"fmt"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/utils/conv"
	json "github.com/bytedance/sonic"
	"github.com/cilium/fake"
	"github.com/stretchr/testify/assert"
	"github.com/zhangyunhao116/fastrand"
)

func TestMuxLocalManager_StoreToPersist(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "persist_test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tempDir) })
	configStr := fmt.Sprintf(`{"tracker": {"memory": {"persistFile": "%s/persist.dat","enablePersist":true},"ttl":600}}`, tempDir)
	err = json.Unmarshal(conv.UnsafeStringToBytes(configStr), &config.AppConfig)
	if err != nil {
		t.Fatal(err)
	}
	m := NewMuxLocalManager(10)
	// generate 100000 peers
	now := uint32(time.Now().Unix())
	for i := 0; i < 100; i++ {
		infoHash := rand.Text()[:20]
		for j := 0; j < 1000; j++ {
			var addr netip.Addr
			if fastrand.Uint64()%2 == 0 {
				addr = netip.MustParseAddr(fake.IP(fake.WithIPv4()))
			} else {
				addr = netip.MustParseAddr(fake.IP(fake.WithIPv6()))
			}
			peer := common.NewPeer(
				common.ToPeerKey(rand.Text()[:20]),
				addr,
				uint16(fastrand.Intn(65534)),
				fastrand.Uint32()%2 == 0,
				common.PeerEvent_Started,
				model.SourceHTTP,
				now,
			)
			m.pickWorker(conv.UnsafeStringToBytes(infoHash)).DirectStore(infoHash, peer)
		}
	}
	// test store to persist
	m.StoreToPersist()

	// load from persist
	m2 := NewMuxLocalManager(10)
	m2.LoadFromPersist()
	statistic1, err := m.GetStatistic(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	statistic2, err := m2.GetStatistic(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i, s2 := range statistic2.Shards {
		assert.Equal(t, s2.TotalPeers, statistic1.Shards[i].TotalPeers)
		assert.Equal(t, s2.TotalTorrents, statistic1.Shards[i].TotalTorrents)
	}
}

func TestMuxLocalManager_PersistDisableSaveUA(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "persist_ua_test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tempDir) })

	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })

	// 1. Round-trip with disableSaveUA = false preserves UA.
	configStr := fmt.Sprintf(`{"tracker": {"memory": {"persistFile": "%s/persist.dat","enablePersist":true},"ttl":600,"disableSaveUA":false}}`, tempDir)
	if err := json.Unmarshal(conv.UnsafeStringToBytes(configStr), &config.AppConfig); err != nil {
		t.Fatal(err)
	}
	m := NewMuxLocalManager(4)
	ih := "persist-ih-000000001"
	p := common.NewPeer(
		common.ToPeerKey("persist-peer-0000001"),
		netip.MustParseAddr("8.8.8.8"),
		6881,
		false,
		common.PeerEvent_Started,
		model.SourceHTTP,
		uint32(time.Now().Unix()),
	)
	m.pickWorker(conv.UnsafeStringToBytes(ih)).DirectStoreWithUA(ih, p, "Deluge/2.1.1")
	m.StoreToPersist()

	mLoaded := NewMuxLocalManager(4)
	mLoaded.LoadFromPersist()
	peers, err := mLoaded.GetPeers(t.Context(), ih)
	assert.NoError(t, err)
	if assert.Len(t, peers, 1) {
		assert.Equal(t, "Deluge/2.1.1", peers[0].UserAgent)
	}

	// 2. Round-trip with disableSaveUA = true strips UA on load.
	m.StoreToPersist()
	config.AppConfig.Tracker.DisableSaveUA = true
	mDisabled := NewMuxLocalManager(4)
	mDisabled.LoadFromPersist()
	peers2, err := mDisabled.GetPeers(t.Context(), ih)
	assert.NoError(t, err)
	if assert.Len(t, peers2, 1) {
		assert.Equal(t, "", peers2[0].UserAgent)
	}
}

func TestMuxLocalManager_PersistFieldsExpiryAndCorrupt(t *testing.T) {
	tempDir := t.TempDir()
	prev := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prev })

	configStr := fmt.Sprintf(`{"tracker": {"memory": {"persistFile": "%s/persist.dat","enablePersist":true},"ttl":600,"disableSaveUA":false}}`, tempDir)
	if err := json.Unmarshal(conv.UnsafeStringToBytes(configStr), &config.AppConfig); err != nil {
		t.Fatal(err)
	}

	m := NewMuxLocalManager(4)
	ih := "persist-edge-0000001"
	now := uint32(time.Now().Unix())
	longUA := make([]byte, common.MaxUALength)
	for i := range longUA {
		longUA[i] = 'A' + byte(i%26)
	}

	liveV6 := common.NewPeer(
		common.ToPeerKey("live-v6-peer-0000001"),
		netip.MustParseAddr("2001:db8::42"),
		51413,
		true,
		common.PeerEvent_Completed,
		model.SourceUDP,
		now,
	)
	expiredV4 := common.NewPeer(
		common.ToPeerKey("old--v4-peer-0000002"),
		netip.MustParseAddr("198.51.100.7"),
		6881,
		false,
		common.PeerEvent_Started,
		model.SourceHTTP,
		now-1200,
	)
	m.pickWorker(conv.UnsafeStringToBytes(ih)).DirectStoreWithUA(ih, liveV6, string(longUA))
	m.pickWorker(conv.UnsafeStringToBytes(ih)).DirectStoreWithUA(ih, expiredV4, "OldClient/1.0")
	m.StoreToPersist()

	// Drop a legacy/corrupt shard file alongside the v2 snapshot to ensure it is skipped cleanly.
	assert.NoError(t, os.WriteFile(tempDir+"/persist.dat.999", []byte("legacy-non-trk2-payload"), 0644))

	m2 := NewMuxLocalManager(4)
	m2.LoadFromPersist()

	got, err := m2.GetPeers(t.Context(), ih)
	assert.NoError(t, err)
	if assert.Len(t, got, 1) {
		assert.Equal(t, liveV6, got[0].Peer)
		assert.Equal(t, string(longUA), got[0].UserAgent)
	}
}
