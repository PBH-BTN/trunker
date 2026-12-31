package middleware

import (
	"context"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/bytedance/gg/gcond"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
)

func LogSlowQuery() app.HandlerFunc {
	isMemory := config.AppConfig == nil || config.AppConfig.Tracker.Mode == config.RunningModeMemory
	slowTime := gcond.If(isMemory, time.Millisecond*100, time.Second*3)
	return func(ctx context.Context, c *app.RequestContext) {
		now := time.Now()
		c.Next(ctx)
		cost := time.Since(now)
		if cost > slowTime {
			hlog.CtxInfof(ctx, "slow query, req: %s, status: %d, resp_bytes: %d, cost: %s",
				c.Request.RequestURI(), c.Response.StatusCode(), len(c.Response.Body()), cost.String())
		}
	}
}
