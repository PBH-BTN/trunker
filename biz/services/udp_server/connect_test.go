package udp_server

import (
	"context"
	"encoding/binary"
	"net"
	"testing"

	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/dchest/siphash"
	"github.com/panjf2000/gnet/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSipHash24_OfficialVectors(t *testing.T) {
	// Key: 00 01 02 ... 0f (little-endian uint64 pairs).
	var key [16]byte
	for i := range key {
		key[i] = byte(i)
	}
	k0 := binary.LittleEndian.Uint64(key[0:8])
	k1 := binary.LittleEndian.Uint64(key[8:16])

	vectors := []struct {
		length int
		want   uint64
	}{
		{0, 0x726fdb47dd0e0e31},
		{1, 0x74f839c593dc67fd},
		{2, 0x0d6c8009d9a94f5a},
		{7, 0xab0200f58b01d137},
		{8, 0x93f5f5799a932462},
		{15, 0xa129ca6149be45e5},
	}

	for _, tc := range vectors {
		msg := make([]byte, tc.length)
		for i := range msg {
			msg[i] = byte(i)
		}
		got := siphash.Hash(k0, k1, msg)
		assert.Equal(t, tc.want, got, "len=%d got=%#x want=%#x", tc.length, got, tc.want)
	}
}

func TestStatelessConnectionID_Lifecycle(t *testing.T) {
	now := int64(1200) // bucket 10 (1200 / 120)
	s := NewUDPServer()
	s.nowUnix = func() int64 { return now }

	addrV4Short := &net.UDPAddr{IP: net.IPv4(1, 2, 3, 4).To4(), Port: 6881}
	addrV4Mapped := &net.UDPAddr{IP: net.ParseIP("1.2.3.4"), Port: 6881}
	addrOtherIP := &net.UDPAddr{IP: net.IPv4(1, 2, 3, 5).To4(), Port: 6881}
	addrOtherPort := &net.UDPAddr{IP: net.IPv4(1, 2, 3, 4).To4(), Port: 6882}
	addrV6 := &net.UDPAddr{IP: net.ParseIP("2001:db8::1"), Port: 51413}

	// Generated at start of bucket 10 (t=1200): valid through end of bucket 11 (t=1439).
	cid := s.generateConnectionID(addrV4Short)
	require.NotEqual(t, ProtocolID, cid)
	assert.Equal(t, cid, s.generateConnectionID(addrV4Mapped), "IPv4 and IPv4-mapped IPv6 must match")

	for _, ts := range []int64{1200, 1319, 1320, 1439} {
		now = ts
		assert.True(t, s.validateConnectionID(cid, addrV4Short), "expected valid at t=%d", ts)
		assert.True(t, s.validateConnectionID(cid, addrV4Mapped), "expected v4-mapped valid at t=%d", ts)
	}

	// Expired at start of bucket 12 (t=1440).
	now = 1440
	assert.False(t, s.validateConnectionID(cid, addrV4Short))

	// Worst-case generation at end of bucket 10 (t=1319): still valid for full 120s (until t=1439).
	now = 1319
	cidEnd := s.generateConnectionID(addrV4Short)
	now = 1439
	assert.True(t, s.validateConnectionID(cidEnd, addrV4Short))
	now = 1440
	assert.False(t, s.validateConnectionID(cidEnd, addrV4Short))

	// Invalid for mismatched IP, mismatched port, forged CID, ProtocolID, or different server secret.
	now = 1200
	assert.False(t, s.validateConnectionID(cid, addrOtherIP))
	assert.False(t, s.validateConnectionID(cid, addrOtherPort))
	assert.False(t, s.validateConnectionID(cid^0xdeadbeef, addrV4Short))
	assert.False(t, s.validateConnectionID(ProtocolID, addrV4Short))

	otherServer := NewUDPServer()
	otherServer.nowUnix = func() int64 { return now }
	assert.False(t, otherServer.validateConnectionID(cid, addrV4Short))

	// IPv6 lifecycle works independently.
	cidV6 := s.generateConnectionID(addrV6)
	assert.NotEqual(t, ProtocolID, cidV6)
	assert.True(t, s.validateConnectionID(cidV6, addrV6))
	assert.False(t, s.validateConnectionID(cidV6, addrV4Short))
}

type stubGnetConn struct {
	gnet.Conn
	in     []byte
	out    []byte
	remote net.Addr
}

func (c *stubGnetConn) Next(n int) ([]byte, error) {
	if n < 0 || n >= len(c.in) {
		buf := c.in
		c.in = nil
		return buf, nil
	}
	buf := c.in[:n]
	c.in = c.in[n:]
	return buf, nil
}

func (c *stubGnetConn) Write(p []byte) (int, error) {
	c.out = append(c.out, p...)
	return len(p), nil
}

func (c *stubGnetConn) RemoteAddr() net.Addr {
	return c.remote
}

func makeUDPHeader(cid uint64, action uint32, tid uint32) []byte {
	var buf [16]byte
	binary.BigEndian.PutUint64(buf[0:8], cid)
	binary.BigEndian.PutUint32(buf[8:12], action)
	binary.BigEndian.PutUint32(buf[12:16], tid)
	return buf[:]
}

func TestHandleRequest_StatelessConnectAndReject(t *testing.T) {
	ctx := context.Background()
	now := int64(2400) // bucket 20
	s := NewUDPServer()
	s.nowUnix = func() int64 { return now }

	clientAddr := &net.UDPAddr{IP: net.IPv4(203, 0, 113, 10).To4(), Port: 40000}
	wrongIP := &net.UDPAddr{IP: net.IPv4(203, 0, 113, 11).To4(), Port: 40000}
	wrongPort := &net.UDPAddr{IP: net.IPv4(203, 0, 113, 10).To4(), Port: 40001}

	// 1. Connect returns 16-byte BEP 15 response with valid stateless CID.
	const tid uint32 = 0x12345678
	connectConn := &stubGnetConn{
		in:     makeUDPHeader(ProtocolID, ActionConnect, tid),
		remote: clientAddr,
	}
	action, err := s.handleRequest(ctx, connectConn)
	require.NoError(t, err)
	assert.Equal(t, metrics.UDPActionConnect, action)
	require.Len(t, connectConn.out, 16)
	assert.Equal(t, ActionConnect, binary.BigEndian.Uint32(connectConn.out[0:4]))
	assert.Equal(t, tid, binary.BigEndian.Uint32(connectConn.out[4:8]))
	cid := binary.BigEndian.Uint64(connectConn.out[8:16])
	assert.True(t, s.validateConnectionID(cid, clientAddr))

	// 2. Valid empty scrape succeeds with the stateless CID.
	scrapeOK := &stubGnetConn{
		in:     makeUDPHeader(cid, ActionScrape, tid+1),
		remote: clientAddr,
	}
	action, err = s.handleRequest(ctx, scrapeOK)
	require.NoError(t, err)
	assert.Equal(t, metrics.UDPActionScrape, action)
	require.Len(t, scrapeOK.out, 8)
	assert.Equal(t, ActionScrape, binary.BigEndian.Uint32(scrapeOK.out[0:4]))
	assert.Equal(t, tid+1, binary.BigEndian.Uint32(scrapeOK.out[4:8]))

	// 3. Reject wrong IP, wrong port, forged CID, and expired CID.
	rejectCases := []struct {
		name   string
		cid    uint64
		remote net.Addr
		ts     int64
	}{
		{"wrong IP", cid, wrongIP, now},
		{"wrong port", cid, wrongPort, now},
		{"forged CID", cid ^ 1, clientAddr, now},
		{"protocol ID as CID", ProtocolID, clientAddr, now},
		{"expired CID", cid, clientAddr, now + 2*connectionWindowSeconds},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			now = tc.ts
			c := &stubGnetConn{
				in:     makeUDPHeader(tc.cid, ActionScrape, tid+2),
				remote: tc.remote,
			}
			gotAction, gotErr := s.handleRequest(ctx, c)
			require.NoError(t, gotErr)
			assert.Equal(t, metrics.UDPActionUnknown, gotAction)
			require.GreaterOrEqual(t, len(c.out), 8)
			assert.Equal(t, ActionError, binary.BigEndian.Uint32(c.out[0:4]))
			assert.Equal(t, tid+2, binary.BigEndian.Uint32(c.out[4:8]))
			assert.Equal(t, "connection expired", string(c.out[8:]))
		})
	}
}

func TestStatelessConnectionID_ZeroAlloc(t *testing.T) {
	s := NewUDPServer()
	s.nowUnix = func() int64 { return 1200 }
	addrs := []*net.UDPAddr{
		{IP: net.IPv4(198, 51, 100, 7).To4(), Port: 6881},
		{IP: net.ParseIP("2001:db8::42"), Port: 51413},
	}
	for _, addr := range addrs {
		cid := s.generateConnectionID(addr)
		assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
			_ = s.generateConnectionID(addr)
		}), "generateConnectionID allocated for %v", addr)
		assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
			_ = s.validateConnectionID(cid, addr)
		}), "validateConnectionID allocated for %v", addr)
	}
}

func BenchmarkConnectionID_Generate(b *testing.B) {
	s := NewUDPServer()
	s.nowUnix = func() int64 { return 1200 }
	addr := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7).To4(), Port: 6881}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.generateConnectionID(addr)
	}
}

func BenchmarkConnectionID_ValidateCurrent(b *testing.B) {
	s := NewUDPServer()
	s.nowUnix = func() int64 { return 1200 }
	addr := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7).To4(), Port: 6881}
	cid := s.generateConnectionID(addr)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.validateConnectionID(cid, addr)
	}
}

func BenchmarkConnectionID_ValidatePrevious(b *testing.B) {
	now := int64(1200)
	s := NewUDPServer()
	s.nowUnix = func() int64 { return now }
	addr := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7).To4(), Port: 6881}
	cid := s.generateConnectionID(addr)
	now = 1320
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.validateConnectionID(cid, addr)
	}
}

func BenchmarkConnectionID_ValidateInvalid(b *testing.B) {
	s := NewUDPServer()
	s.nowUnix = func() int64 { return 1200 }
	addr := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7).To4(), Port: 6881}
	cid := s.generateConnectionID(addr) ^ 0x1234
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.validateConnectionID(cid, addr)
	}
}
