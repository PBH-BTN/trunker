package udp_server

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"runtime/debug"
	"time"

	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/PBH-BTN/trunker/utils/collections/mapx"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/hitoshi44/go-uid64"
	"github.com/panjf2000/gnet/v2"
)

type connection struct {
	id         uint64
	remoteAddr net.Addr
	time       time.Time
}

type UDPServer struct {
	gnet.BuiltinEventEngine

	eng            gnet.Engine
	id             *uid64.Generator
	connectionList mapx.Map[uint64, *connection]
}

func (s *UDPServer) OnBoot(eng gnet.Engine) (action gnet.Action) {
	s.eng = eng
	return gnet.None
}

func (s *UDPServer) OnTick() (delay time.Duration, action gnet.Action) {
	go s.cleanConnection()
	return time.Minute * 2, gnet.None
}

func NewUDPServer() *UDPServer {
	generator, _ := uid64.NewGenerator(0)
	s := &UDPServer{
		id:             generator,
		connectionList: mapx.NewSyncMap[uint64, *connection](),
	}
	return s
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
		if err := s.handleConnection(ctx, conn.RemoteAddr(), transactionID, conn); err != nil {
			hlog.CtxErrorf(ctx, "failed to handle connection:%s", err.Error())
			return metrics.UDPActionConnect, err
		}
		return metrics.UDPActionConnect, nil
	}

	if c, ok := s.connectionList.Load(connectionID); ok {
		if c.remoteAddr.String() != conn.RemoteAddr().String() {
			responseError(conn, transactionID, errors.New("connection mismatch"))
			return metrics.UDPActionUnknown, nil
		}
		var (
			udpAction metrics.UDPAction
			reqErr    error
		)
		switch action {
		case ActionAnnounce:
			udpAction = metrics.UDPActionAnnounce
			reqErr = s.handleAnnounce(ctx, conn.RemoteAddr().(*net.UDPAddr), transactionID, conn, headerBuf[16:])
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
	} else {
		responseError(conn, transactionID, errors.New("connection expired"))
		return metrics.UDPActionUnknown, nil
	}

}
