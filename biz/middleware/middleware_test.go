package middleware

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRejectRateLimited(t *testing.T) {
	prev := config.AppConfig
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TrackerId: "default"},
	}
	t.Cleanup(func() { config.AppConfig = prev })

	t.Run("tracker route returns 429 bencode with retry", func(t *testing.T) {
		c := app.NewContext(0)
		c.Request.URI().SetPath("/announce")
		rejectRateLimited(c)

		assert.True(t, c.IsAborted())
		assert.Equal(t, consts.StatusTooManyRequests, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, "d14:failure reason16:too many request8:retry in3:60010:tracker id7:defaulte", string(c.Response.Body()))
	})

	t.Run("admin route returns 429 JSON", func(t *testing.T) {
		c := app.NewContext(0)
		c.Request.URI().SetPath("/admin/statistic")
		rejectRateLimited(c)

		assert.True(t, c.IsAborted())
		assert.Equal(t, consts.StatusTooManyRequests, c.Response.StatusCode())
		assert.Contains(t, string(c.Response.Header.ContentType()), "application/json")

		var body map[string]any
		require.NoError(t, json.Unmarshal(c.Response.Body(), &body))
		assert.Equal(t, float64(consts.StatusTooManyRequests), body["code"])
		assert.Equal(t, "too many request", body["message"])
	})
}

func TestLogSlowQueryDoesNotPanic(t *testing.T) {
	mw := LogSlowQuery()
	c := app.NewContext(0)
	c.Request.URI().SetPath("/announce")
	c.Response.SetStatusCode(consts.StatusOK)
	c.Response.SetBody([]byte{0xff, 0xfe, 0x00, 0x01})
	mw(context.Background(), c)
	assert.Equal(t, consts.StatusOK, c.Response.StatusCode())
}
