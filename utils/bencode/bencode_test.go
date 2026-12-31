package bencode

import (
	"errors"
	"testing"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/cristalhq/bencode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setTestTrackerConfig(trackerID string) func() {
	prev := config.AppConfig
	config.AppConfig = &config.Config{
		Tracker: config.TrackerConfig{TrackerId: trackerID},
	}
	return func() {
		config.AppConfig = prev
	}
}

type testFastValue struct {
	raw string
}

func (v testFastValue) AppendBencode(dst []byte) []byte {
	return append(dst, v.raw...)
}

func TestResponseHelpers(t *testing.T) {
	defer setTestTrackerConfig("default")()

	t.Run("ResponseOkFast", func(t *testing.T) {
		c := app.NewContext(0)
		ResponseOkFast(c, testFastValue{raw: "d8:completei1ee"})
		assert.Equal(t, consts.StatusOK, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, "d8:completei1ee", string(c.Response.Body()))
	})

	t.Run("ResponseErr", func(t *testing.T) {
		c := app.NewContext(0)
		ResponseErr(c, errors.New("bad request"))
		assert.Equal(t, consts.StatusBadRequest, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, "d14:failure reason11:bad request8:retry in5:never10:tracker id7:defaulte", string(c.Response.Body()))
	})

	t.Run("ResponseErrWithRetry", func(t *testing.T) {
		c := app.NewContext(0)
		ResponseErrWithRetry(c, errors.New("busy"))
		assert.Equal(t, consts.StatusBadRequest, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, "d14:failure reason4:busy8:retry in3:60010:tracker id7:defaulte", string(c.Response.Body()))
	})

	t.Run("ResponseOk FastAppendBencode compact and basic", func(t *testing.T) {
		compact := &model.AnnounceCompactResponse{
			Interval:   1800,
			Peers:      []byte{1, 2, 3, 4, 0x1a, 0xe1},
			ExternalIp: "1234",
			TrackerId:  "default",
			Complete:   2,
			Incomplete: 3,
		}
		refCompact, err := bencode.Marshal(compact)
		require.NoError(t, err)
		c := app.NewContext(0)
		ResponseOk(c, compact)
		assert.Equal(t, consts.StatusOK, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, string(refCompact), string(c.Response.Body()))

		basic := &model.AnnounceBasicResponse{
			Interval: 1800,
			Peers: []*model.Peer{
				{ID: "01234567890123456789", IP: "1.2.3.4", Port: 6881},
			},
			ExternalIp: "1234",
			TrackerId:  "default",
			Complete:   2,
			Incomplete: 3,
		}
		refBasic, err := bencode.Marshal(basic)
		require.NoError(t, err)
		c = app.NewContext(0)
		ResponseOk(c, basic)
		assert.Equal(t, consts.StatusOK, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, string(refBasic), string(c.Response.Body()))
	})

	t.Run("ResponseOk fallback ScrapeResponse", func(t *testing.T) {
		scrape := model.ScrapeResponse{
			Files: map[string]*model.ScrapeFile{
				"01234567890123456789": {Complete: 1, Incomplete: 2, Downloaded: 3},
			},
		}
		ref, err := bencode.Marshal(scrape)
		require.NoError(t, err)
		c := app.NewContext(0)
		ResponseOk(c, scrape)
		assert.Equal(t, consts.StatusOK, c.Response.StatusCode())
		assert.Equal(t, consts.MIMETextPlainUTF8, string(c.Response.Header.ContentType()))
		assert.Equal(t, string(ref), string(c.Response.Body()))
	})
}

func TestResponseZeroAlloc(t *testing.T) {
	defer setTestTrackerConfig("default")()

	c := app.NewContext(0)
	errBadReq := errors.New("bad request")

	// Pre-warm Hertz response BodyBuffer.
	ResponseErr(c, errBadReq)
	c.Response.BodyBuffer().B = make([]byte, 0, 1024)

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		c.Response.BodyBuffer().Reset()
		ResponseOkFast(c, testFastValue{raw: "d8:completei1ee"})
	}), "ResponseOkFast allocated")

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		c.Response.BodyBuffer().Reset()
		ResponseErr(c, errBadReq)
	}), "ResponseErr allocated")
}
