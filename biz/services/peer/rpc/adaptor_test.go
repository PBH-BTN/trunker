package rpc

import (
	"net/netip"
	"testing"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/kitex_gen/pbh/btn/trunker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnnounceRequestCommonToIDL(t *testing.T) {
	t.Run("UDP IPv4 Addr populated into Ipv4", func(t *testing.T) {
		req := &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: "01234567890123456789",
				PeerID:   "abcdefghij0123456789",
				Port:     6881,
			},
			Addr:      netip.MustParseAddr("203.0.113.5"),
			PeerEvent: model.PeerEventCompleted,
			Source:    model.SourceUDP,
		}
		got := announceRequestCommonToIDL(req)
		require.NotNil(t, got)
		assert.Equal(t, "203.0.113.5", got.Ipv4)
		assert.Empty(t, got.Ipv6)
		assert.Equal(t, trunker.PeerEvent_completed, got.Event)
	})

	t.Run("UDP IPv6 Addr populated into Ipv6", func(t *testing.T) {
		req := &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				InfoHash: "01234567890123456789",
				PeerID:   "abcdefghij0123456789",
				Port:     51413,
			},
			Addr:      netip.MustParseAddr("2001:db8::5"),
			PeerEvent: model.PeerEventStopped,
			Source:    model.SourceUDP,
		}
		got := announceRequestCommonToIDL(req)
		require.NotNil(t, got)
		assert.Empty(t, got.Ipv4)
		assert.Equal(t, "2001:db8::5", got.Ipv6)
		assert.Equal(t, trunker.PeerEvent_stopped, got.Event)
	})

	t.Run("explicit string IP preserved and Event fallback works", func(t *testing.T) {
		req := &model.AnnounceRequest{
			HttpAnnounceRequest: model.HttpAnnounceRequest{
				IP:    "1.1.1.1",
				Event: "started",
			},
			Addr: netip.MustParseAddr("2.2.2.2"),
		}
		got := announceRequestCommonToIDL(req)
		require.NotNil(t, got)
		assert.Equal(t, "1.1.1.1", got.Ip)
		assert.Empty(t, got.Ipv4)
		assert.Empty(t, got.Ipv6)
		assert.Equal(t, trunker.PeerEvent_started, got.Event)
	})
}
