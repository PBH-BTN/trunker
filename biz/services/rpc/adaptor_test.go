package rpc

import (
	"testing"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/kitex_gen/pbh/btn/trunker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnnounceRequestIDLToCommon(t *testing.T) {
	req := &trunker.AnnounceRequest{
		InfoHash: "01234567890123456789",
		PeerId:   "abcdefghij0123456789",
		Event:    trunker.PeerEvent_completed,
		Source:   trunker.Source_UDP,
		Compact:  true,
	}
	got := announceRequestIDLToCommon(req)
	require.NotNil(t, got)
	assert.Empty(t, got.Event)
	assert.Equal(t, model.PeerEventCompleted, got.PeerEvent)
	assert.Equal(t, model.PeerEventCompleted, got.ResolvedEvent())

	// Out-of-range enum maps safely to Unknown.
	req.Event = trunker.PeerEvent(999)
	got = announceRequestIDLToCommon(req)
	require.NotNil(t, got)
	assert.Equal(t, model.PeerEventUnknown, got.PeerEvent)
}
