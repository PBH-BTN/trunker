package udp_server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"testing"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubPeerManager struct {
	peer.PeerManager
	lastReq   *model.AnnounceRequest
	peers     []common.Peer
	scrapes   map[string]*model.ScrapeFile
	scrapeErr error
}

func (m *stubPeerManager) HandleAnnouncePeer(_ context.Context, req *model.AnnounceRequest) ([]common.Peer, error) {
	cp := *req
	// Copy unsafe-aliased strings for safe assertions after handler returns.
	cp.InfoHash = string([]byte(req.InfoHash))
	cp.PeerID = string([]byte(req.PeerID))
	m.lastReq = &cp
	return m.peers, nil
}

func (m *stubPeerManager) Scrape(_ context.Context, infoHash string) (*model.ScrapeFile, error) {
	if m.scrapeErr != nil {
		return nil, m.scrapeErr
	}
	if sf, ok := m.scrapes[infoHash]; ok {
		return sf, nil
	}
	return &model.ScrapeFile{}, nil
}

func buildAnnounceBodyV4(infoHash, peerID string, downloaded, left, uploaded uint64, event uint32, ip [4]byte, numWant uint32, port uint16) []byte {
	buf := make([]byte, 82)
	copy(buf[0:20], infoHash)
	copy(buf[20:40], peerID)
	binary.BigEndian.PutUint64(buf[40:48], downloaded)
	binary.BigEndian.PutUint64(buf[48:56], left)
	binary.BigEndian.PutUint64(buf[56:64], uploaded)
	binary.BigEndian.PutUint32(buf[64:68], event)
	copy(buf[68:72], ip[:])
	binary.BigEndian.PutUint32(buf[76:80], numWant)
	binary.BigEndian.PutUint16(buf[80:82], port)
	return buf
}

func buildAnnounceBodyV6(infoHash, peerID string, downloaded, left, uploaded uint64, event uint32, ip [16]byte, numWant uint32, port uint16) []byte {
	buf := make([]byte, 94)
	copy(buf[0:20], infoHash)
	copy(buf[20:40], peerID)
	binary.BigEndian.PutUint64(buf[40:48], downloaded)
	binary.BigEndian.PutUint64(buf[48:56], left)
	binary.BigEndian.PutUint64(buf[56:64], uploaded)
	binary.BigEndian.PutUint32(buf[64:68], event)
	copy(buf[68:84], ip[:])
	binary.BigEndian.PutUint32(buf[88:92], numWant)
	binary.BigEndian.PutUint16(buf[92:94], port)
	return buf
}

func TestParseUDPEvent(t *testing.T) {
	cases := []struct {
		raw  uint32
		want model.PeerEvent
	}{
		{0, model.PeerEventStarted},
		{1, model.PeerEventCompleted},
		{2, model.PeerEventStarted},
		{3, model.PeerEventStopped},
		{4, model.PeerEventUnknown},
		{258, model.PeerEventUnknown}, // would truncate to 2 under int8 cast
		{0xffffffff, model.PeerEventUnknown},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, parseUDPEvent(tc.raw), "raw=%d", tc.raw)
	}
}

func TestParseAnnounceRequest(t *testing.T) {
	ih := "01234567890123456789"
	pid := "-qB4650-123456789012"
	remoteV4 := netip.MustParseAddr("198.51.100.10")
	remoteV6 := netip.MustParseAddr("2001:db8::10")

	t.Run("V4 announced IP vs fallback", func(t *testing.T) {
		body := buildAnnounceBodyV4(ih, pid, 11, 22, 33, 3, [4]byte{203, 0, 113, 7}, 50, 6881)
		var req model.AnnounceRequest
		parseAnnounceRequestV4(&req, body, remoteV4, true)
		assert.Equal(t, ih, req.InfoHash)
		assert.Equal(t, pid, req.PeerID)
		assert.Equal(t, int64(11), req.Downloaded)
		assert.Equal(t, int64(22), req.Left)
		assert.Equal(t, int64(33), req.Uploaded)
		assert.Equal(t, model.PeerEventStopped, req.PeerEvent)
		assert.Equal(t, netip.MustParseAddr("203.0.113.7"), req.Addr)
		assert.Equal(t, 50, req.NumWant)
		assert.Equal(t, 6881, req.Port)
		assert.Empty(t, req.IPv4)
		assert.Empty(t, req.Event)

		// useAnnounceIP=false keeps remoteAddr
		parseAnnounceRequestV4(&req, body, remoteV4, false)
		assert.Equal(t, remoteV4, req.Addr)

		// 0.0.0.0 falls back to remoteAddr
		zeroBody := buildAnnounceBodyV4(ih, pid, 0, 0, 0, 1, [4]byte{}, 10, 51413)
		parseAnnounceRequestV4(&req, zeroBody, remoteV4, true)
		assert.Equal(t, model.PeerEventCompleted, req.PeerEvent)
		assert.Equal(t, remoteV4, req.Addr)
	})

	t.Run("V6 announced IP, unspecified, and v4-mapped fallback", func(t *testing.T) {
		announced := netip.MustParseAddr("2001:db8::99")
		body := buildAnnounceBodyV6(ih, pid, 44, 55, 66, 2, announced.As16(), 80, 51413)
		var req model.AnnounceRequest
		parseAnnounceRequestV6(&req, body, remoteV6, true)
		assert.Equal(t, model.PeerEventStarted, req.PeerEvent)
		assert.Equal(t, announced, req.Addr)
		assert.Equal(t, 80, req.NumWant)
		assert.Equal(t, 51413, req.Port)
		assert.Empty(t, req.IPv6)

		// useAnnounceIP=false
		parseAnnounceRequestV6(&req, body, remoteV6, false)
		assert.Equal(t, remoteV6, req.Addr)

		// :: falls back to remoteV6
		zeroBody := buildAnnounceBodyV6(ih, pid, 0, 0, 0, 0, [16]byte{}, 20, 6881)
		parseAnnounceRequestV6(&req, zeroBody, remoteV6, true)
		assert.Equal(t, remoteV6, req.Addr)

		// ::ffff:1.2.3.4 falls back to remoteV6
		mapped := netip.MustParseAddr("::ffff:1.2.3.4")
		mappedBody := buildAnnounceBodyV6(ih, pid, 0, 0, 0, 0, mapped.As16(), 20, 6881)
		parseAnnounceRequestV6(&req, mappedBody, remoteV6, true)
		assert.Equal(t, remoteV6, req.Addr)
	})

	t.Run("zero alloc", func(t *testing.T) {
		bodyV4 := buildAnnounceBodyV4(ih, pid, 11, 22, 33, 2, [4]byte{203, 0, 113, 7}, 50, 6881)
		bodyV6 := buildAnnounceBodyV6(ih, pid, 44, 55, 66, 1, netip.MustParseAddr("2001:db8::99").As16(), 80, 51413)
		var req model.AnnounceRequest

		assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
			parseAnnounceRequestV4(&req, bodyV4, remoteV4, true)
		}), "parseAnnounceRequestV4 allocated")
		assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
			parseAnnounceRequestV6(&req, bodyV6, remoteV6, true)
		}), "parseAnnounceRequestV6 allocated")
	})
}

func makeUDPTestPeers() []common.Peer {
	return []common.Peer{
		common.NewPeer(common.ToPeerKey("p1000000000000000001"), netip.MustParseAddr("1.2.3.4"), 6881, false, common.PeerEvent_Started, model.SourceUDP, 1),
		common.NewPeer(common.ToPeerKey("p2000000000000000002"), netip.Addr{}, 6882, false, common.PeerEvent_Started, model.SourceUDP, 1),
		common.NewPeer(common.ToPeerKey("p3000000000000000003"), netip.MustParseAddr("2001:db8::42"), 51413, true, common.PeerEvent_Started, model.SourceUDP, 1),
	}
}

func TestAppendAnnounceResponse(t *testing.T) {
	peers := makeUDPTestPeers()

	// IPv4 client receives only valid IPv4 peers (6 bytes each).
	v4Out := appendAnnounceResponse(nil, 0x11223344, 1800, 5, 9, peers, false)
	require.Len(t, v4Out, 20+6)
	assert.Equal(t, ActionAnnounce, binary.BigEndian.Uint32(v4Out[0:4]))
	assert.Equal(t, uint32(0x11223344), binary.BigEndian.Uint32(v4Out[4:8]))
	assert.Equal(t, uint32(1800), binary.BigEndian.Uint32(v4Out[8:12]))
	assert.Equal(t, uint32(5), binary.BigEndian.Uint32(v4Out[12:16]))
	assert.Equal(t, uint32(9), binary.BigEndian.Uint32(v4Out[16:20]))
	assert.Equal(t, []byte{1, 2, 3, 4}, v4Out[20:24])
	assert.Equal(t, uint16(6881), binary.BigEndian.Uint16(v4Out[24:26]))

	// IPv6 client receives v4-mapped (12B prefix + 6B) and v6 (18B).
	v6Out := appendAnnounceResponse(nil, 0x55667788, 900, 2, 7, peers, true)
	require.Len(t, v6Out, 20+18+18)
	assert.Equal(t, ActionAnnounce, binary.BigEndian.Uint32(v6Out[0:4]))
	assert.Equal(t, uint32(0x55667788), binary.BigEndian.Uint32(v6Out[4:8]))
	assert.Equal(t, uint32(900), binary.BigEndian.Uint32(v6Out[8:12]))
	assert.Equal(t, uint32(2), binary.BigEndian.Uint32(v6Out[12:16]))
	assert.Equal(t, uint32(7), binary.BigEndian.Uint32(v6Out[16:20]))
	assert.Equal(t, v4MappedPrefix[:], v6Out[20:32])
	assert.Equal(t, []byte{1, 2, 3, 4}, v6Out[32:36])
	assert.Equal(t, uint16(6881), binary.BigEndian.Uint16(v6Out[36:38]))
	assert.Equal(t, netip.MustParseAddr("2001:db8::42").AsSlice(), v6Out[38:54])
	assert.Equal(t, uint16(51413), binary.BigEndian.Uint16(v6Out[54:56]))

	// Zero-alloc with pre-sized dst.
	dst := make([]byte, 0, 256)
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		dst = appendAnnounceResponse(dst[:0], 1, 1800, 5, 9, peers, true)
	}))
}

func TestUDPHandlersEndToEnd(t *testing.T) {
	prevCfg := config.AppConfig
	config.AppConfig = &config.Config{Tracker: config.TrackerConfig{TTL: 1800, UseAnnounceIP: true}}
	defer func() { config.AppConfig = prevCfg }()

	ih1 := "11111111111111111111"
	ih2 := "22222222222222222222"
	pid := "-qB4650-000000000001"
	mgr := &stubPeerManager{
		peers: makeUDPTestPeers(),
		scrapes: map[string]*model.ScrapeFile{
			ih1: {Seeder: 3, Complete: 4, Incomplete: 5},
			ih2: {Seeder: 7, Complete: 8, Incomplete: 9},
		},
	}
	s := NewUDPServer()
	s.peerManager = mgr
	ctx := context.Background()

	t.Run("handleAnnounce IPv4", func(t *testing.T) {
		conn := &stubGnetConn{}
		remote := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 1).To4(), Port: 40000}
		body := buildAnnounceBodyV4(ih1, pid, 0, 100, 0, 2, [4]byte{203, 0, 113, 9}, 50, 6881)
		require.NoError(t, s.handleAnnounce(ctx, remote, 10, conn, body))
		require.NotNil(t, mgr.lastReq)
		assert.Equal(t, ih1, mgr.lastReq.InfoHash)
		assert.Equal(t, model.PeerEventStarted, mgr.lastReq.PeerEvent)
		assert.Equal(t, netip.MustParseAddr("203.0.113.9"), mgr.lastReq.Addr)
		require.Len(t, conn.out, 20+6)
		assert.Equal(t, ActionAnnounce, binary.BigEndian.Uint32(conn.out[0:4]))
		assert.Equal(t, uint32(10), binary.BigEndian.Uint32(conn.out[4:8]))
		interval := binary.BigEndian.Uint32(conn.out[8:12])
		assert.True(t, interval >= 1700 && interval <= 1900, "interval=%d", interval)
		assert.Equal(t, uint32(5), binary.BigEndian.Uint32(conn.out[12:16]))
		assert.Equal(t, uint32(3), binary.BigEndian.Uint32(conn.out[16:20]))
	})

	t.Run("handleAnnounce IPv6", func(t *testing.T) {
		conn := &stubGnetConn{}
		remote := &net.UDPAddr{IP: net.ParseIP("2001:db8::1"), Port: 40000}
		body := buildAnnounceBodyV6(ih1, pid, 0, 0, 0, 1, [16]byte{}, 50, 51413)
		require.NoError(t, s.handleAnnounce(ctx, remote, 11, conn, body))
		require.NotNil(t, mgr.lastReq)
		assert.Equal(t, model.PeerEventCompleted, mgr.lastReq.PeerEvent)
		assert.Equal(t, netip.MustParseAddr("2001:db8::1"), mgr.lastReq.Addr)
		require.Len(t, conn.out, 20+18+18)
	})

	t.Run("handleAnnounce v4 packet over IPv6", func(t *testing.T) {
		conn := &stubGnetConn{}
		remote := &net.UDPAddr{IP: net.ParseIP("2001:db8::2"), Port: 40000}
		body := buildAnnounceBodyV4(ih1, pid, 0, 100, 0, 3, [4]byte{203, 0, 113, 9}, 50, 6881)
		require.NoError(t, s.handleAnnounce(ctx, remote, 12, conn, body))
		require.NotNil(t, mgr.lastReq)
		assert.Equal(t, model.PeerEventStopped, mgr.lastReq.PeerEvent)
		// Must ignore embedded IPv4 and use remote IPv6 address.
		assert.Equal(t, netip.MustParseAddr("2001:db8::2"), mgr.lastReq.Addr)
		require.Len(t, conn.out, 20+18+18)
	})

	t.Run("handleScrape multi hash", func(t *testing.T) {
		conn := &stubGnetConn{}
		buf := append([]byte(ih1), ih2...)
		require.NoError(t, s.handleScrape(ctx, 20, conn, buf))
		require.Len(t, conn.out, 8+24)
		assert.Equal(t, ActionScrape, binary.BigEndian.Uint32(conn.out[0:4]))
		assert.Equal(t, uint32(20), binary.BigEndian.Uint32(conn.out[4:8]))
		assert.Equal(t, uint32(3), binary.BigEndian.Uint32(conn.out[8:12]))
		assert.Equal(t, uint32(4), binary.BigEndian.Uint32(conn.out[12:16]))
		assert.Equal(t, uint32(5), binary.BigEndian.Uint32(conn.out[16:20]))
		assert.Equal(t, uint32(7), binary.BigEndian.Uint32(conn.out[20:24]))
		assert.Equal(t, uint32(8), binary.BigEndian.Uint32(conn.out[24:28]))
		assert.Equal(t, uint32(9), binary.BigEndian.Uint32(conn.out[28:32]))
	})

	t.Run("responseError", func(t *testing.T) {
		conn := &stubGnetConn{}
		responseError(conn, 99, errors.New("boom"))
		require.Len(t, conn.out, 12)
		assert.Equal(t, ActionError, binary.BigEndian.Uint32(conn.out[0:4]))
		assert.Equal(t, uint32(99), binary.BigEndian.Uint32(conn.out[4:8]))
		assert.Equal(t, "boom", string(conn.out[8:]))
	})
}

func makeBenchUDPPeers(n int) []common.Peer {
	peers := make([]common.Peer, n)
	for i := 0; i < n; i++ {
		var addr netip.Addr
		if i%2 == 0 {
			addr = netip.AddrFrom4([4]byte{198, 51, 100, byte(i%254 + 1)})
		} else {
			addr = netip.MustParseAddr(fmt.Sprintf("2001:db8::%x", i+1))
		}
		peers[i] = common.NewPeer(common.ToPeerKey(fmt.Sprintf("p%019d", i)), addr, uint16(6881+i), false, common.PeerEvent_Started, model.SourceUDP, 1)
	}
	return peers
}

func BenchmarkParseAnnounceRequestV4(b *testing.B) {
	body := buildAnnounceBodyV4("01234567890123456789", "-qB4650-123456789012", 1, 2, 3, 2, [4]byte{203, 0, 113, 7}, 50, 6881)
	remote := netip.MustParseAddr("198.51.100.10")
	var req model.AnnounceRequest
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		parseAnnounceRequestV4(&req, body, remote, true)
	}
}

func BenchmarkParseAnnounceRequestV6(b *testing.B) {
	body := buildAnnounceBodyV6("01234567890123456789", "-qB4650-123456789012", 1, 2, 3, 2, netip.MustParseAddr("2001:db8::99").As16(), 50, 51413)
	remote := netip.MustParseAddr("2001:db8::10")
	var req model.AnnounceRequest
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		parseAnnounceRequestV6(&req, body, remote, true)
	}
}

func BenchmarkAppendAnnounceResponseV4(b *testing.B) {
	peers := makeBenchUDPPeers(50)
	dst := make([]byte, 0, 2048)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = appendAnnounceResponse(dst[:0], 1, 1800, 25, 25, peers, false)
	}
}

func BenchmarkAppendAnnounceResponseV6(b *testing.B) {
	peers := makeBenchUDPPeers(50)
	dst := make([]byte, 0, 2048)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = appendAnnounceResponse(dst[:0], 1, 1800, 25, 25, peers, true)
	}
}
