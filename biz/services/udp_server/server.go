package udp_server

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"runtime/debug"
	"time"

	"github.com/PBH-BTN/trunker/biz/services/peer"
	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/panjf2000/gnet/v2"
)

type UDPServer struct {
	gnet.BuiltinEventEngine

	eng          gnet.Engine
	connSecretK0 uint64           // immutable per-process SipHash-2-4 secret key half (k0)
	connSecretK1 uint64           // immutable per-process SipHash-2-4 secret key half (k1)
	nowUnix      func() int64     // optional test clock; nil uses time.Now().Unix()
	peerManager  peer.PeerManager // optional test peer manager; nil uses peer.GetPeerManager()
}

func (s *UDPServer) getPeerManager() peer.PeerManager {
	if s.peerManager != nil {
		return s.peerManager
	}
	return peer.GetPeerManager()
}

func (s *UDPServer) OnBoot(eng gnet.Engine) (action gnet.Action) {
	s.eng = eng
	return gnet.None
}

// NewUDPServer initializes a UDPServer with a fresh CSPRNG 128-bit SipHash-2-4 secret
// so stateless BEP 15 connection IDs cannot be forged by off-path spoofers.
func NewUDPServer() *UDPServer {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		panic("failed to generate UDP connection secret: " + err.Error())
	}
	return &UDPServer{
		connSecretK0: binary.LittleEndian.Uint64(key[0:8]),
		connSecretK1: binary.LittleEndian.Uint64(key[8:16]),
	}
}

var errInvalidRequest = errors.New("invalid request")

func classifyUDPError(err error) metrics.UDPErrorReason {
	if errors.Is(err, errInvalidRequest) {
		return metrics.UDPErrorInvalidRequest
	}
	return metrics.UDPErrorInternal
}

func (s *UDPServer) OnTraffic(conn gnet.Conn) gnet.Action {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*8)
	defer cancel()
	metricsOn := metrics.Enabled()
	var start time.Time
	if metricsOn {
		start = time.Now()
	}
	defer func() {
		if err := recover(); err != nil {
			hlog.CtxErrorf(ctx, "panic:%s", err)
			println(string(debug.Stack()))
		}
	}()
	action, err := s.handleRequest(ctx, conn)
	if err != nil {
		hlog.CtxErrorf(ctx, "failed to handle request:%s", err.Error())
		if metricsOn {
			metrics.RecordUDPRequestError(action, classifyUDPError(err))
		}
	}
	if metricsOn {
		metrics.RecordUDPRequest(action)
		metrics.ObserveUDPLatency(action, float64(time.Since(start).Microseconds()))
	}

	return gnet.None
}

func (s *UDPServer) handleRequest(ctx context.Context, conn gnet.Conn) (metrics.UDPAction, error) {
	headerBuf, err := conn.Next(-1) // connection_id or protocol_id
	if err != nil || len(headerBuf) < 16 {
		return metrics.UDPActionUnknown, errInvalidRequest
	}
	connectionID := binary.BigEndian.Uint64(headerBuf[:8])
	action := binary.BigEndian.Uint32(headerBuf[8:12])
	transactionID := binary.BigEndian.Uint32(headerBuf[12:16])
	if connectionID == ProtocolID && action == ActionConnect {
		if err := s.handleConnection(conn.RemoteAddr(), transactionID, conn); err != nil {
			hlog.CtxErrorf(ctx, "failed to handle connection:%s", err.Error())
			return metrics.UDPActionConnect, err
		}
		return metrics.UDPActionConnect, nil
	}

	// Stateless validation cannot distinguish expired, forged, or IP/port-mismatched IDs;
	// reply uniformly with "connection expired" so clients re-run the connect handshake.
	if !s.validateConnectionID(connectionID, conn.RemoteAddr()) {
		responseError(conn, transactionID, errors.New("connection expired"))
		return metrics.UDPActionUnknown, nil
	}

	var (
		udpAction metrics.UDPAction
		reqErr    error
	)
	switch action {
	case ActionAnnounce:
		udpAction = metrics.UDPActionAnnounce
		remoteUDP, ok := conn.RemoteAddr().(*net.UDPAddr)
		if !ok {
			reqErr = errInvalidRequest
		} else {
			reqErr = s.handleAnnounce(ctx, remoteUDP, transactionID, conn, headerBuf[16:])
		}
	case ActionScrape:
		udpAction = metrics.UDPActionScrape
		reqErr = s.handleScrape(ctx, transactionID, conn, headerBuf[16:])
	default:
		udpAction = metrics.UDPActionUnknown
		reqErr = errors.New("invalid action")
	}
	if reqErr != nil {
		responseError(conn, transactionID, reqErr)
	}
	return udpAction, nil
}
