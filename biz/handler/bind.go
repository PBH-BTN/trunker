package handler

import (
	"errors"
	"math"
	"strconv"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/utils/conv"
	"github.com/cloudwego/hertz/pkg/app"
)

var (
	errMissingRequiredParam = errors.New("missing required query parameter")
	errInvalidQueryValue    = errors.New("invalid query parameter value")
)

const (
	defaultAnnounceNumWant = 50
	defaultAnnounceCompact = 1
)

// bindAnnounceRequest parses HTTP announce query parameters into req without reflection.
// String fields alias Hertz's decoded query buffer via conv.UnsafeBytesToString and are
// valid for the synchronous lifetime of the request handler.
func bindAnnounceRequest(c *app.RequestContext, req *model.HttpAnnounceRequest) error {
	req.NumWant = defaultAnnounceNumWant
	req.Compact = defaultAnnounceCompact

	var (
		hasInfoHash bool
		hasPeerID   bool
		hasPort     bool
		bindErr     error
	)

	c.QueryArgs().VisitAll(func(k, v []byte) {
		if bindErr != nil {
			return
		}
		switch string(k) {
		case "info_hash":
			if !hasInfoHash {
				req.InfoHash = conv.UnsafeBytesToString(v)
				hasInfoHash = true
			}
		case "peer_id":
			if !hasPeerID {
				req.PeerID = conv.UnsafeBytesToString(v)
				hasPeerID = true
			}
		case "event":
			if req.Event == "" {
				req.Event = conv.UnsafeBytesToString(v)
			}
		case "ip":
			if req.IP == "" {
				req.IP = conv.UnsafeBytesToString(v)
			}
		case "ipv4":
			if req.IPv4 == "" {
				req.IPv4 = conv.UnsafeBytesToString(v)
			}
		case "ipv6":
			if req.IPv6 == "" {
				req.IPv6 = conv.UnsafeBytesToString(v)
			}
		case "port":
			if !hasPort && len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil {
					bindErr = err
					return
				}
				req.Port = int(n)
				hasPort = true
			}
		case "uploaded":
			if len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil {
					bindErr = err
					return
				}
				req.Uploaded = n
			}
		case "downloaded":
			if len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil {
					bindErr = err
					return
				}
				req.Downloaded = n
			}
		case "left":
			if len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil {
					bindErr = err
					return
				}
				req.Left = n
			}
		case "numwant":
			if len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil {
					bindErr = err
					return
				}
				req.NumWant = int(n)
			}
		case "compact":
			if len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil || n < math.MinInt8 || n > math.MaxInt8 {
					bindErr = errInvalidQueryValue
					return
				}
				req.Compact = int8(n)
			}
		case "type":
			if len(v) > 0 {
				n, err := parseQueryInt64(v)
				if err != nil || n < math.MinInt8 || n > math.MaxInt8 {
					bindErr = errInvalidQueryValue
					return
				}
				req.Type = model.PeerType(n)
			}
		}
	})

	if bindErr != nil {
		return bindErr
	}
	if !hasInfoHash || !hasPeerID || !hasPort {
		return errMissingRequiredParam
	}
	return nil
}

// bindScrapeRequest parses one or more info_hash query parameters into req without reflection.
func bindScrapeRequest(c *app.RequestContext, req *model.ScrapeRequest) {
	req.InfoHashes = req.InfoHashes[:0]
	c.QueryArgs().VisitAll(func(k, v []byte) {
		if string(k) == "info_hash" {
			req.InfoHashes = append(req.InfoHashes, conv.UnsafeBytesToString(v))
		}
	})
}

func parseQueryInt64(b []byte) (int64, error) {
	n, err := strconv.ParseInt(conv.UnsafeBytesToString(b), 10, 64)
	if err != nil {
		return 0, errInvalidQueryValue
	}
	return n, nil
}
