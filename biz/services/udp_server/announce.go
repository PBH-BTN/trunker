package udp_server

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/PBH-BTN/trunker/utils/conv"
	"github.com/bytedance/gopkg/lang/fastrand"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/panjf2000/gnet/v2"
)

var v4MappedPrefix = [12]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff}

func appendAnnounceResponse(dst []byte, tid, interval, leechers, seeders uint32, peers []common.Peer, isIPv6 bool) []byte {
	dst = binary.BigEndian.AppendUint32(dst, ActionAnnounce)
	dst = binary.BigEndian.AppendUint32(dst, tid)
	dst = binary.BigEndian.AppendUint32(dst, interval)
	dst = binary.BigEndian.AppendUint32(dst, leechers)
	dst = binary.BigEndian.AppendUint32(dst, seeders)
	for i := range peers {
		p := &peers[i]
		if !p.HasValidAddr() {
			continue
		}
		if isIPv6 {
			if p.IsIPv6() {
				dst = append(dst, p.Compact[:18]...)
			} else {
				dst = append(dst, v4MappedPrefix[:]...)
				dst = append(dst, p.Compact[:6]...)
			}
		} else if !p.IsIPv6() {
			dst = append(dst, p.Compact[:6]...)
		}
	}
	return dst
}

func (s *UDPServer) handleAnnounce(ctx context.Context, remote *net.UDPAddr, tid uint32, c gnet.Conn, b []byte) error {
	remoteAddr, ok := netip.AddrFromSlice(remote.IP)
	if !ok {
		return errors.New("invalid remote address")
	}
	remoteAddr = remoteAddr.Unmap()
	isIPv6 := remoteAddr.Is6()
	useAnnounceIP := common.UseAnnounceIP()

	var req model.AnnounceRequest
	if !isIPv6 {
		if len(b) < 82 {
			return errors.New("invalid announce request")
		}
		parseAnnounceRequestV4(&req, b, remoteAddr, useAnnounceIP)
	} else {
		if len(b) < 94 {
			if len(b) >= 82 { // some client send v4 packet to v6, such as qbittorrent
				parseAnnounceRequestV4(&req, b, remoteAddr, false)
			} else {
				return errors.New("invalid announce request")
			}
		} else {
			parseAnnounceRequestV6(&req, b, remoteAddr, useAnnounceIP)
		}
	}
	req.ClientIP = remote.IP
	req.Type = model.PeerTypeBittorrent
	req.Source = model.SourceUDP
	metrics.RecordAnnounce(metrics.SourceUDP, req.PeerID)
	mgr := s.getPeerManager()
	res, err := mgr.HandleAnnouncePeer(ctx, &req)
	if err != nil {
		return err
	}
	scrape, err := mgr.Scrape(ctx, req.InfoHash)
	if err != nil {
		return err
	}
	var ttl int64
	if config.AppConfig != nil {
		ttl = config.AppConfig.Tracker.TTL
	}
	interval := uint32(max(int64(0), ttl+int64(fastrand.Intn(201)-100)))
	peerCap := len(res) * 6
	if isIPv6 {
		peerCap = len(res) * 18
	}
	bp := getUDPRespBuf(20 + peerCap)
	defer putUDPRespBuf(bp)

	out := appendAnnounceResponse(*bp, tid, interval, uint32(scrape.Incomplete), uint32(scrape.Seeder), res, isIPv6)
	*bp = out
	_, err = c.Write(out)
	if err != nil {
		hlog.CtxErrorf(ctx, "failed to write to connection:%s", err.Error())
		return nil
	}
	return nil
}

func (s *UDPServer) handleScrape(ctx context.Context, tid uint32, conn gnet.Conn, buf []byte) error {
	n := len(buf)
	mgr := s.getPeerManager()
	bp := getUDPRespBuf(8 + (n/20)*12)
	defer putUDPRespBuf(bp)

	out := *bp
	out = binary.BigEndian.AppendUint32(out, ActionScrape)
	out = binary.BigEndian.AppendUint32(out, tid)
	for i := 0; i+20 <= n; i += 20 {
		scrape, err := mgr.Scrape(ctx, conv.UnsafeBytesToString(buf[i:i+20]))
		if err != nil {
			*bp = out
			return err
		}
		out = binary.BigEndian.AppendUint32(out, uint32(scrape.Seeder))     // seeders 4
		out = binary.BigEndian.AppendUint32(out, uint32(scrape.Complete))   // completed 4
		out = binary.BigEndian.AppendUint32(out, uint32(scrape.Incomplete)) // leechers 4
	}
	*bp = out
	_, err := conn.Write(out)
	if err != nil {
		hlog.CtxErrorf(ctx, "failed to write to connection:%s", err.Error())
		return nil
	}
	return nil
}
