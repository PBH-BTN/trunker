package udp_server

import (
	"encoding/binary"
	"net"
	"net/netip"
	"time"

	"github.com/dchest/siphash"
	"github.com/panjf2000/gnet/v2"
)

// Stateless BEP 15 connection IDs are derived as SipHash-2-4(secret, ip || port || bucket).
// No per-connection state is stored server-side, making connect handling immune to
// connect-flood memory exhaustion and eliminating the need for periodic cleanup ticks.
//
// connectionWindowSeconds sets the rotating bucket size. Accepting both the current
// and previous buckets guarantees every issued ID stays valid for [120s, 240s).
const connectionWindowSeconds int64 = 120

func (s *UDPServer) currentUnix() int64 {
	if s.nowUnix != nil {
		return s.nowUnix()
	}
	return time.Now().Unix()
}

// connectionIDForBucket derives the deterministic connection ID for remote in the given time bucket.
func (s *UDPServer) connectionIDForBucket(remote net.Addr, bucket int64) uint64 {
	var cid uint64
	// Fast path for standard UDP addresses without an IPv6 zone: pack into a 26-byte stack buffer
	// ([0:16] canonical IP, [16:18] big-endian port, [18:26] little-endian bucket) with zero allocs.
	if ua, ok := remote.(*net.UDPAddr); ok && ua != nil && ua.Zone == "" {
		if addr, ok := netip.AddrFromSlice(ua.IP); ok {
			// Unmap().As16() normalizes IPv4 and IPv4-mapped IPv6 to identical 16 bytes without allocating.
			ip16 := addr.Unmap().As16()
			var buf [26]byte
			copy(buf[0:16], ip16[:])
			binary.BigEndian.PutUint16(buf[16:18], uint16(ua.Port))
			binary.LittleEndian.PutUint64(buf[18:26], uint64(bucket))
			cid = siphash.Hash(s.connSecretK0, s.connSecretK1, buf[:])
			// Never emit BEP 15's magic ProtocolID as a live connection ID.
			if cid == ProtocolID {
				cid ^= 1
			}
			return cid
		}
	}

	// Fallback for scoped IPv6 (non-empty Zone) or non-*net.UDPAddr implementations.
	var rs string
	if remote != nil {
		rs = remote.String()
	}
	if len(rs) <= 64 {
		var buf [72]byte
		copy(buf[:], rs)
		binary.LittleEndian.PutUint64(buf[len(rs):len(rs)+8], uint64(bucket))
		cid = siphash.Hash(s.connSecretK0, s.connSecretK1, buf[:len(rs)+8])
	} else {
		buf := make([]byte, len(rs)+8)
		copy(buf, rs)
		binary.LittleEndian.PutUint64(buf[len(rs):], uint64(bucket))
		cid = siphash.Hash(s.connSecretK0, s.connSecretK1, buf)
	}
	// Never emit BEP 15's magic ProtocolID as a live connection ID.
	if cid == ProtocolID {
		cid ^= 1
	}
	return cid
}

// generateConnectionID issues a stateless connection ID bound to remote and the current time bucket.
func (s *UDPServer) generateConnectionID(remote net.Addr) uint64 {
	bucket := s.currentUnix() / connectionWindowSeconds
	return s.connectionIDForBucket(remote, bucket)
}

// validateConnectionID checks cid against both the current and previous buckets to tolerate
// bucket rollovers. Both buckets are always computed to avoid leaking which window matched.
func (s *UDPServer) validateConnectionID(cid uint64, remote net.Addr) bool {
	if cid == ProtocolID {
		return false
	}
	bucket := s.currentUnix() / connectionWindowSeconds
	cur := s.connectionIDForBucket(remote, bucket)
	prev := s.connectionIDForBucket(remote, bucket-1)
	return cid == cur || cid == prev
}

/*
connect request:

Offset  Size            Name            Value
0       64-bit integer  protocol_id     0x41727101980 // magic constant
8       32-bit integer  action          0 // connect
12      32-bit integer  transaction_id
16
connect response:

Offset  Size            Name            Value
0       32-bit integer  action          0 // connect
4       32-bit integer  transaction_id
8       64-bit integer  connection_id
*/
func (s *UDPServer) handleConnection(remote net.Addr, tid uint32, conn gnet.Conn) error {
	cid := s.generateConnectionID(remote)
	// Fixed 16-byte stack response avoids bytes.Buffer and binary.Write reflection allocations.
	var resp [16]byte
	binary.BigEndian.PutUint32(resp[0:4], ActionConnect)
	binary.BigEndian.PutUint32(resp[4:8], tid)
	binary.BigEndian.PutUint64(resp[8:16], cid)
	_, err := conn.Write(resp[:])
	return err
}

func responseError(c gnet.Conn, tid uint32, err error) {
	reason := err.Error()
	bp := getUDPRespBuf(8 + len(reason))
	defer putUDPRespBuf(bp)

	out := *bp
	out = binary.BigEndian.AppendUint32(out, ActionError)
	out = binary.BigEndian.AppendUint32(out, tid)
	out = append(out, reason...)
	*bp = out
	_, _ = c.Write(out)
}
