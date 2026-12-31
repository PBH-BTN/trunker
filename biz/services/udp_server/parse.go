package udp_server

import (
	"encoding/binary"
	"net/netip"
	"sync"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/utils/conv"
)

const ProtocolID = uint64(0x41727101980)

const (
	ActionConnect  = uint32(0)
	ActionAnnounce = uint32(1)
	ActionScrape   = uint32(2)
	ActionError    = uint32(3)
)

const (
	udpRespBufDefaultCap = 2048
	udpRespBufMaxPoolCap = 64 * 1024
)

var udpRespBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, udpRespBufDefaultCap)
		return &b
	},
}

func getUDPRespBuf(minCap int) *[]byte {
	bp := udpRespBufPool.Get().(*[]byte)
	if cap(*bp) < minCap {
		*bp = make([]byte, 0, minCap)
	} else {
		*bp = (*bp)[:0]
	}
	return bp
}

func putUDPRespBuf(bp *[]byte) {
	if cap(*bp) <= udpRespBufMaxPoolCap {
		*bp = (*bp)[:0]
		udpRespBufPool.Put(bp)
	}
}

// parseUDPEvent maps BEP 15 event codes (0: none, 1: completed, 2: started, 3: stopped)
// to model.PeerEvent. Event 0 (none) maps to PeerEventStarted to preserve existing behavior
// for periodic announces / clients that omit event.
func parseUDPEvent(raw uint32) model.PeerEvent {
	switch raw {
	case 0: // none
		return model.PeerEventStarted
	case 1:
		return model.PeerEventCompleted
	case 2:
		return model.PeerEventStarted
	case 3:
		return model.PeerEventStopped
	default:
		return model.PeerEventUnknown
	}
}

/*
announce request:

Offset  Size    Name    Value
0       64-bit integer  connection_id
8       32-bit integer  action          1 // announce
12      32-bit integer  transaction_id
16      20-byte string  info_hash
36      20-byte string  peer_id
56      64-bit integer  downloaded
64      64-bit integer  left
72      64-bit integer  uploaded
80      32-bit integer  event           0 // 0: none; 1: completed; 2: started; 3: stopped
84      32-bit integer  IP address      0 // default
88      32-bit integer  key
92      32-bit integer  num_want        -1 // default
96      16-bit integer  port
*/

// parseAnnounceRequestV4 parses an IPv4 BEP 15 announce body (starting at info_hash) into req.
// req.InfoHash and req.PeerID alias buf via conv.UnsafeBytesToString and must not outlive buf.
func parseAnnounceRequestV4(req *model.AnnounceRequest, buf []byte, remoteAddr netip.Addr, useAnnounceIP bool) {
	req.InfoHash = conv.UnsafeBytesToString(buf[0:20])
	req.PeerID = conv.UnsafeBytesToString(buf[20:40])
	req.Downloaded = int64(binary.BigEndian.Uint64(buf[40:48]))
	req.Left = int64(binary.BigEndian.Uint64(buf[48:56]))
	req.Uploaded = int64(binary.BigEndian.Uint64(buf[56:64]))
	req.PeerEvent = parseUDPEvent(binary.BigEndian.Uint32(buf[64:68]))
	addr := remoteAddr
	if useAnnounceIP {
		if announced := netip.AddrFrom4([4]byte(buf[68:72])); !announced.IsUnspecified() {
			addr = announced
		}
	}
	req.Addr = addr
	// key ignored 72:76
	req.NumWant = int(binary.BigEndian.Uint32(buf[76:80]))
	req.Port = int(binary.BigEndian.Uint16(buf[80:82]))
}

// parseAnnounceRequestV6 parses an IPv6 BEP 15 announce body (starting at info_hash) into req.
// req.InfoHash and req.PeerID alias buf via conv.UnsafeBytesToString and must not outlive buf.
func parseAnnounceRequestV6(req *model.AnnounceRequest, buf []byte, remoteAddr netip.Addr, useAnnounceIP bool) {
	req.InfoHash = conv.UnsafeBytesToString(buf[0:20])
	req.PeerID = conv.UnsafeBytesToString(buf[20:40])
	req.Downloaded = int64(binary.BigEndian.Uint64(buf[40:48]))
	req.Left = int64(binary.BigEndian.Uint64(buf[48:56]))
	req.Uploaded = int64(binary.BigEndian.Uint64(buf[56:64]))
	req.PeerEvent = parseUDPEvent(binary.BigEndian.Uint32(buf[64:68]))
	addr := remoteAddr
	if useAnnounceIP {
		if announced := netip.AddrFrom16([16]byte(buf[68:84])); !announced.IsUnspecified() && !announced.Is4In6() {
			addr = announced
		}
	}
	req.Addr = addr
	// key ignored 84:88
	req.NumWant = int(binary.BigEndian.Uint32(buf[88:92]))
	req.Port = int(binary.BigEndian.Uint16(buf[92:94]))
}
