package http

import (
	"context"
	"net"
	"net/netip"
	"reflect"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol"
)

func TestGetClientIP(t *testing.T) {
	type args struct {
		c *app.RequestContext
	}
	header1 := protocol.RequestHeader{}
	header1.Set("X-Forwarded-For", "192.168.1.1")
	header2 := protocol.RequestHeader{}
	header2.Set("X-Real-IP", "2a09:bac5:2431:e6::17:358")
	header3 := protocol.RequestHeader{}
	header3.Set("X-Forwarded-For", "2a09:bac5:2431:e6::17:358,2a09:bac5:2431:e6::17:358")
	header4 := protocol.RequestHeader{}
	header4.Set("X-Forwarded-For", "invalid, 203.0.113.9, 10.0.0.1")
	tests := []struct {
		name string
		args args
		want net.IP
	}{
		{
			"ipv4",
			args{
				&app.RequestContext{
					Request: protocol.Request{
						Header: header1,
					},
				},
			},
			net.IPv4(192, 168, 1, 1),
		},
		{
			"ipv6",
			args{
				&app.RequestContext{
					Request: protocol.Request{
						Header: header2,
					},
				},
			},
			net.ParseIP("2a09:bac5:2431:e6::17:358"),
		},
		{
			"multi ipv6",
			args{
				&app.RequestContext{
					Request: protocol.Request{
						Header: header3,
					},
				},
			},
			net.ParseIP("2a09:bac5:2431:e6::17:358"),
		},
		{
			"csv with spaces",
			args{
				&app.RequestContext{
					Request: protocol.Request{
						Header: header4,
					},
				},
			},
			net.IPv4(203, 0, 113, 9),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetClientIP(context.Background(), tt.args.c); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("GetClientIP() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetClientAddrZeroAlloc(t *testing.T) {
	c := &app.RequestContext{}
	c.Request.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	ctx := context.Background()

	got := GetClientAddr(ctx, c)
	if got != netip.MustParseAddr("203.0.113.9") {
		t.Fatalf("unexpected addr: %v", got)
	}
	allocs := testing.AllocsPerRun(1000, func() {
		_ = GetClientAddr(ctx, c)
	})
	if allocs != 0 {
		t.Fatalf("GetClientAddr allocated %v times", allocs)
	}
}
