package handler

import (
	"testing"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBindAnnounceRequestMatchesHertzBind(t *testing.T) {
	queries := []string{
		"info_hash=%01%02%03%04%05%06%07%08%09%0a%0b%0c%0d%0e%0f%10%11%12%13%14&peer_id=-qB4650-123456789012&port=6881&uploaded=100&downloaded=200&left=300&event=started&compact=1&numwant=80&ip=1.2.3.4&ipv4=5.6.7.8&ipv6=2001%3Adb8%3A%3A1",
		"info_hash=01234567890123456789&peer_id=abcdefghij0123456789&port=51413", // defaults: numwant=50, compact=1
		"info_hash=01234567890123456789&peer_id=abcdefghij0123456789&port=6881&compact=0&numwant=20&event=stopped",
	}

	for _, qs := range queries {
		c1 := app.NewContext(0)
		c1.Request.URI().SetQueryString(qs)
		var want model.HttpAnnounceRequest
		require.NoError(t, c1.Bind(&want))

		c2 := app.NewContext(0)
		c2.Request.URI().SetQueryString(qs)
		var got model.HttpAnnounceRequest
		require.NoError(t, bindAnnounceRequest(c2, &got))

		assert.Equal(t, want, got, "query=%s", qs)
	}
}

func TestBindAnnounceRequestErrors(t *testing.T) {
	cases := []struct {
		name string
		qs   string
	}{
		{"missing info_hash", "peer_id=abcdefghij0123456789&port=6881"},
		{"missing peer_id", "info_hash=01234567890123456789&port=6881"},
		{"missing port", "info_hash=01234567890123456789&peer_id=abcdefghij0123456789"},
		{"non-numeric port", "info_hash=01234567890123456789&peer_id=abcdefghij0123456789&port=abc"},
		{"compact overflow int8", "info_hash=01234567890123456789&peer_id=abcdefghij0123456789&port=6881&compact=200"},
		{"invalid left", "info_hash=01234567890123456789&peer_id=abcdefghij0123456789&port=6881&left=xyz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := app.NewContext(0)
			c.Request.URI().SetQueryString(tc.qs)
			var req model.HttpAnnounceRequest
			assert.Error(t, bindAnnounceRequest(c, &req))
		})
	}
}

func TestBindAnnounceRequestZeroAlloc(t *testing.T) {
	c := app.NewContext(0)
	c.Request.URI().SetQueryString("info_hash=01234567890123456789&peer_id=-qB4650-123456789012&port=6881&uploaded=100&downloaded=200&left=300&event=started&compact=1&numwant=50")
	// Trigger Hertz lazy QueryArgs parsing once before measuring bindAnnounceRequest itself.
	_ = c.QueryArgs()

	var req model.HttpAnnounceRequest
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		req = model.HttpAnnounceRequest{}
		_ = bindAnnounceRequest(c, &req)
	}), "bindAnnounceRequest allocated")
}

func TestBindScrapeRequest(t *testing.T) {
	c := app.NewContext(0)
	c.Request.URI().SetQueryString("info_hash=11111111111111111111&info_hash=22222222222222222222&other=ignored")
	var req model.ScrapeRequest
	bindScrapeRequest(c, &req)
	assert.Equal(t, []string{"11111111111111111111", "22222222222222222222"}, req.InfoHashes)
}

func TestParseWSMessage(t *testing.T) {
	t.Run("announce with offers", func(t *testing.T) {
		raw := []byte(`{"action":"announce","info_hash":"01234567890123456789","peer_id":"abcdefghij0123456789","numwant":10,"event":"started","offers":[{"offer_id":"o1","offer":{"type":"offer","sdp":"v=0"}}]}`)
		msg, err := parseWSMessage(raw)
		require.NoError(t, err)
		assert.Equal(t, "announce", msg.Action)
		assert.False(t, msg.hasAnswer())
		ih, err := decodeWSInfoHashString(msg.InfoHash)
		require.NoError(t, err)
		assert.Equal(t, "01234567890123456789", ih)
		assert.Equal(t, "abcdefghij0123456789", msg.PeerID)
		assert.Equal(t, 10, msg.NumWant)
		require.Len(t, msg.Offers, 1)
		assert.Equal(t, "o1", msg.Offers[0].OfferID)
	})

	t.Run("answer frame", func(t *testing.T) {
		raw := []byte(`{"action":"announce","info_hash":"01234567890123456789","to_peer_id":"target12345678901234","answer":{"type":"answer","sdp":"v=0"}}`)
		msg, err := parseWSMessage(raw)
		require.NoError(t, err)
		assert.True(t, msg.hasAnswer())
		assert.Equal(t, "target12345678901234", msg.ToPeerID)
	})

	t.Run("scrape single and array", func(t *testing.T) {
		msg1, err := parseWSMessage([]byte(`{"action":"scrape","info_hash":"ih1"}`))
		require.NoError(t, err)
		list1, err := decodeWSScrapeInfoHashes(msg1.InfoHash)
		require.NoError(t, err)
		assert.Equal(t, []string{"ih1"}, list1)

		msg2, err := parseWSMessage([]byte(`{"action":"scrape","info_hash":["ih1","ih2"]}`))
		require.NoError(t, err)
		list2, err := decodeWSScrapeInfoHashes(msg2.InfoHash)
		require.NoError(t, err)
		assert.Equal(t, []string{"ih1", "ih2"}, list2)
	})
}
