package http

import (
	"bytes"
	"context"
	"net"
	"net/netip"

	"github.com/PBH-BTN/trunker/utils/conv"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
)

var ipHeader = []string{
	"X-Forwarded-For",
	"X-Real-IP",
}

// parseFirstAddrInCSV scans a comma-separated IP header value without allocating.
func parseFirstAddrInCSV(raw []byte) (netip.Addr, bool) {
	for len(raw) > 0 {
		var part []byte
		if idx := bytes.IndexByte(raw, ','); idx >= 0 {
			part = raw[:idx]
			raw = raw[idx+1:]
		} else {
			part = raw
			raw = nil
		}
		part = bytes.TrimSpace(part)
		if len(part) == 0 {
			continue
		}
		if addr, err := netip.ParseAddr(conv.UnsafeBytesToString(part)); err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

// GetClientAddr extracts the client IP as a zero-alloc netip.Addr from proxy headers or c.ClientIP().
func GetClientAddr(ctx context.Context, c *app.RequestContext) netip.Addr {
	// There is a bug in c.ClientIP() while using Unix Domain Socket, unfortunately hertz don't want to fix this.
	// So we have to use this workaround.
	for _, header := range ipHeader {
		raw := c.Request.Header.Peek(header)
		if len(raw) > 0 {
			if addr, ok := parseFirstAddrInCSV(raw); ok {
				return addr
			}
			hlog.CtxWarnf(ctx, "invalid ip from header %s:%s", header, raw)
		}
	}
	ip := c.ClientIP()
	if ip == "" {
		hlog.CtxWarnf(ctx, "failed to get client ip,header:%s", c.Request.Header.Header())
		return netip.Addr{}
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

// GetClientIP extracts the client IP as net.IP (16-byte IPv4-in-IPv6 slice for IPv4, matching net.ParseIP).
func GetClientIP(ctx context.Context, c *app.RequestContext) net.IP {
	addr := GetClientAddr(ctx, c)
	if !addr.IsValid() {
		return nil
	}
	if addr.Is4() {
		a4 := addr.As4()
		return net.IPv4(a4[0], a4[1], a4[2], a4[3])
	}
	return net.IP(addr.AsSlice())
}
