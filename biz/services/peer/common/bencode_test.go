package common

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/PBH-BTN/trunker/biz/model"
	utilbencode "github.com/PBH-BTN/trunker/utils/bencode"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cristalhq/bencode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeMixedPeers(n int) []Peer {
	peers := make([]Peer, n)
	for i := 0; i < n; i++ {
		id := ToPeerKey(fmt.Sprintf("peer-%015d", i))
		var addr netip.Addr
		if i%2 == 0 {
			addr = netip.AddrFrom4([4]byte{198, 51, 100, byte(i%254 + 1)})
		} else {
			addr = netip.MustParseAddr(fmt.Sprintf("2001:db8::%x", i+1))
		}
		peers[i] = NewPeer(id, addr, uint16(6881+i), i%3 == 0, PeerEvent_Started, model.SourceHTTP, 1700000000)
	}
	return peers
}

func TestAppendAnnounceCompactBencode(t *testing.T) {
	cases := []struct {
		name      string
		peers     []Peer
		trackerID string
	}{
		{"empty no tracker", nil, ""},
		{"empty with tracker", nil, "Tribbie"},
		{"ipv4 only", []Peer{
			NewPeer(ToPeerKey("p1000000000000000001"), netip.MustParseAddr("1.2.3.4"), 6881, false, PeerEvent_Started, model.SourceHTTP, 1),
			NewPeer(ToPeerKey("p2000000000000000002"), netip.MustParseAddr("5.6.7.8"), 8080, true, PeerEvent_Started, model.SourceHTTP, 1),
		}, "default"},
		{"ipv6 only", []Peer{
			NewPeer(ToPeerKey("p1000000000000000001"), netip.MustParseAddr("2001:db8::1"), 51413, false, PeerEvent_Started, model.SourceUDP, 1),
		}, "default"},
		{"mixed with invalid addr", []Peer{
			NewPeer(ToPeerKey("p1000000000000000001"), netip.MustParseAddr("1.2.3.4"), 6881, false, PeerEvent_Started, model.SourceHTTP, 1),
			NewPeer(ToPeerKey("p2000000000000000002"), netip.Addr{}, 6882, false, PeerEvent_Started, model.SourceHTTP, 1),
			NewPeer(ToPeerKey("p3000000000000000003"), netip.MustParseAddr("2001:db8::42"), 51413, true, PeerEvent_Started, model.SourceUDP, 1),
			NewPeer(ToPeerKey("p4000000000000000004"), netip.MustParseAddr("9.8.7.6"), 9090, true, PeerEvent_Started, model.SourceHTTP, 1),
		}, "default"},
	}

	extIP := string([]byte{203, 0, 113, 1})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			peers4, peers6 := PeersToCompact(tc.peers)
			refStruct := model.AnnounceCompactResponse{
				Interval:   1800,
				Peers:      peers4,
				Peers6:     peers6,
				ExternalIp: extIP,
				TrackerId:  tc.trackerID,
				Complete:   12,
				Incomplete: 34,
			}
			var expected []byte
			var err error
			if tc.trackerID != "" {
				expected, err = bencode.Marshal(refStruct)
				require.NoError(t, err)
			} else {
				expected = refStruct.AppendBencode(nil)
			}
			got := AppendAnnounceCompactBencode(nil, 12, 34, 1800, extIP, tc.trackerID, tc.peers)
			assert.Equal(t, string(expected), string(got))
		})
	}
}

func TestAppendAnnounceBasicBencode(t *testing.T) {
	cases := []struct {
		name      string
		peers     []Peer
		trackerID string
	}{
		{"empty no tracker", nil, ""},
		{"empty with tracker", nil, "Tribbie"},
		{"mixed with invalid addr", []Peer{
			NewPeer(ToPeerKey("p1000000000000000001"), netip.MustParseAddr("1.2.3.4"), 6881, false, PeerEvent_Started, model.SourceHTTP, 1),
			NewPeer(ToPeerKey("p2000000000000000002"), netip.Addr{}, 6882, false, PeerEvent_Started, model.SourceHTTP, 1),
			NewPeer(ToPeerKey("p3000000000000000003"), netip.MustParseAddr("2001:db8::42"), 51413, true, PeerEvent_Started, model.SourceUDP, 1),
		}, "default"},
	}

	extIP := string([]byte{203, 0, 113, 1})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			modelPeers := make([]*model.Peer, len(tc.peers))
			for i := range tc.peers {
				modelPeers[i] = tc.peers[i].ToModel()
			}
			refStruct := model.AnnounceBasicResponse{
				Interval:   1800,
				Peers:      modelPeers,
				ExternalIp: extIP,
				TrackerId:  tc.trackerID,
				Complete:   5,
				Incomplete: 7,
			}
			var expected []byte
			var err error
			if tc.trackerID != "" {
				expected, err = bencode.Marshal(refStruct)
				require.NoError(t, err)
			} else {
				expected = refStruct.AppendBencode(nil)
			}
			got := AppendAnnounceBasicBencode(nil, 5, 7, 1800, extIP, tc.trackerID, tc.peers)
			assert.Equal(t, string(expected), string(got))
		})
	}
}

func TestAppendAnnounceBencodeZeroAlloc(t *testing.T) {
	peers := makeMixedPeers(50)
	extIP := string([]byte{203, 0, 113, 1})
	dst := make([]byte, 0, 8192)

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		dst = AppendAnnounceCompactBencode(dst[:0], 25, 25, 1800, extIP, "default", peers)
	}), "AppendAnnounceCompactBencode allocated")

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		dst = AppendAnnounceBasicBencode(dst[:0], 25, 25, 1800, extIP, "default", peers)
	}), "AppendAnnounceBasicBencode allocated")

	c := app.NewContext(0)
	c.Response.BodyBuffer().B = make([]byte, 0, 8192)
	compactResp := AnnounceResponse{
		Interval:   1800,
		Peers:      peers,
		ExternalIP: extIP,
		TrackerID:  "default",
		Complete:   25,
		Incomplete: 25,
		Compact:    true,
	}
	basicResp := compactResp
	basicResp.Compact = false

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		c.Response.BodyBuffer().Reset()
		utilbencode.ResponseOkFast(c, compactResp)
	}), "ResponseOkFast(AnnounceResponse{Compact: true}) allocated")
	assert.Equal(t, string(AppendAnnounceCompactBencode(nil, 25, 25, 1800, extIP, "default", peers)), string(c.Response.Body()))

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		c.Response.BodyBuffer().Reset()
		utilbencode.ResponseOkFast(c, basicResp)
	}), "ResponseOkFast(AnnounceResponse{Compact: false}) allocated")
	assert.Equal(t, string(AppendAnnounceBasicBencode(nil, 25, 25, 1800, extIP, "default", peers)), string(c.Response.Body()))
}

func BenchmarkAppendAnnounceCompactOld(b *testing.B) {
	peers := makeMixedPeers(50)
	extIP := string([]byte{203, 0, 113, 1})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p4, p6 := PeersToCompact(peers)
		resp := &model.AnnounceCompactResponse{
			Interval:   1800,
			Peers:      p4,
			Peers6:     p6,
			ExternalIp: extIP,
			TrackerId:  "default",
			Complete:   25,
			Incomplete: 25,
		}
		_, _ = bencode.Marshal(resp)
	}
}

func BenchmarkAppendAnnounceCompactNew(b *testing.B) {
	peers := makeMixedPeers(50)
	extIP := string([]byte{203, 0, 113, 1})
	dst := make([]byte, 0, 2048)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = AppendAnnounceCompactBencode(dst[:0], 25, 25, 1800, extIP, "default", peers)
	}
}

func BenchmarkAppendAnnounceBasicOld(b *testing.B) {
	peers := makeMixedPeers(50)
	extIP := string([]byte{203, 0, 113, 1})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		mp := make([]*model.Peer, len(peers))
		for j := range peers {
			mp[j] = peers[j].ToModel()
		}
		_, _ = bencode.Marshal(model.AnnounceBasicResponse{
			Interval:   1800,
			Peers:      mp,
			ExternalIp: extIP,
			TrackerId:  "default",
			Complete:   25,
			Incomplete: 25,
		})
	}
}

func BenchmarkAppendAnnounceBasicNew(b *testing.B) {
	peers := makeMixedPeers(50)
	extIP := string([]byte{203, 0, 113, 1})
	dst := make([]byte, 0, 8192)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = AppendAnnounceBasicBencode(dst[:0], 25, 25, 1800, extIP, "default", peers)
	}
}
