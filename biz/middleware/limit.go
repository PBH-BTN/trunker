package middleware

import (
	"bytes"
	"context"
	"errors"

	"github.com/PBH-BTN/trunker/utils/bencode"
	"github.com/PBH-BTN/trunker/utils/http"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/hertz-contrib/limiter"
)

var (
	errTooManyRequests = errors.New("too many request")
	adminPathExact     = []byte("/admin")
	adminPathPrefix    = []byte("/admin/")
)

func isAdminPath(path []byte) bool {
	return bytes.Equal(path, adminPathExact) || bytes.HasPrefix(path, adminPathPrefix)
}

func rejectRateLimited(ctx *app.RequestContext) {
	ctx.Abort()
	if isAdminPath(ctx.Path()) {
		http.ResponseErrCustom(ctx, consts.StatusTooManyRequests, errTooManyRequests)
		return
	}
	bencode.ResponseErrStatusWithRetry(ctx, consts.StatusTooManyRequests, errTooManyRequests)
}

// AdaptiveLimit CPU sampling algorithm using BBR
func AdaptiveLimit(opts ...limiter.Option) app.HandlerFunc {
	l := limiter.NewLimiter(opts...)
	return func(c context.Context, ctx *app.RequestContext) {
		done, err := l.Allow()
		if err != nil {
			rejectRateLimited(ctx)
			return
		}
		ctx.Next(c)
		done()
	}
}
