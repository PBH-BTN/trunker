package bencode

import (
	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
)

func ResponseOk(c *app.RequestContext, data any) {
	c.Render(consts.StatusOK, BencodeRender{data})
}

func ResponseOkFast[T FastAppendBencode](c *app.RequestContext, data T) {
	c.SetStatusCode(consts.StatusOK)
	c.Response.Header.SetContentType(consts.MIMETextPlainUTF8)
	buf := c.Response.BodyBuffer()
	buf.B = data.AppendBencode(buf.B)
}

func responseErr(c *app.RequestContext, statusCode int, err error, retry string) {
	c.SetStatusCode(statusCode)
	c.Response.Header.SetContentType(consts.MIMETextPlainUTF8)
	var trackerID string
	if config.AppConfig != nil {
		trackerID = config.AppConfig.Tracker.TrackerId
	}
	resp := model.ErrorResponse{
		FailureReason: err.Error(),
		Retry:         retry,
		TrackerId:     trackerID,
	}
	buf := c.Response.BodyBuffer()
	buf.B = resp.AppendBencode(buf.B)
}

func ResponseErr(c *app.RequestContext, err error) {
	responseErr(c, consts.StatusBadRequest, err, "never")
}

func ResponseErrWithRetry(c *app.RequestContext, err error) {
	responseErr(c, consts.StatusBadRequest, err, "600")
}

func ResponseErrStatusWithRetry(c *app.RequestContext, statusCode int, err error) {
	responseErr(c, statusCode, err, "600")
}
