package common

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"net/netip"
	"reflect"
	"testing"
	"unsafe"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertNoPointers(t *testing.T, typ reflect.Type, path string) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Ptr, reflect.Slice, reflect.String, reflect.Map,
		reflect.Chan, reflect.Func, reflect.Interface, reflect.UnsafePointer:
		t.Errorf("pointer-bearing field found at %s (type %s, kind %s)", path, typ, typ.Kind())
	case reflect.Struct:
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			assertNoPointers(t, f.Type, path+"."+f.Name)
		}
	case reflect.Array:
		assertNoPointers(t, typ.Elem(), path+"[]")
	}
}

func TestPointerFreeTypes(t *testing.T) {
	assertNoPointers(t, reflect.TypeOf(Peer{}), "Peer")
	assertNoPointers(t, reflect.TypeOf(PeerKey{}), "PeerKey")
	assertNoPointers(t, reflect.TypeOf(InfoHash{}), "InfoHash")
	assertNoPointers(t, reflect.TypeOf(ScrapeCounter{}), "ScrapeCounter")
	assert.LessOrEqual(t, unsafe.Sizeof(Peer{}), uintptr(48), "Peer struct should be <= 48 bytes")
}

func TestNewPeerAndAddrMethods(t *testing.T) {
	id := ToPeerKey("peer-123456789012345")

	// IPv4
	v4 := netip.MustParseAddr("8.8.8.8")
	p4 := NewPeer(id, v4, 6881, true, PeerEvent_Started, model.SourceHTTP, 1700000000)
	assert.True(t, p4.HasValidAddr())
	assert.False(t, p4.IsIPv6())
	assert.True(t, p4.IsLeftZero())
	assert.Equal(t, uint64(0), p4.LeftForScrape())
	assert.Equal(t, v4, p4.Addr())
	assert.Equal(t, uint16(6881), p4.Port())
	assert.Equal(t, "peer-123456789012345", p4.IDString())
	assert.True(t, p4.IsConnectable())
	assert.Equal(t, net.IPv4(8, 8, 8, 8).To4(), p4.GetIP())

	// IPv6
	v6 := netip.MustParseAddr("2001:4860:4860::8888")
	p6 := NewPeer(id, v6, 51413, false, PeerEvent_Completed, model.SourceUDP, 1700000001)
	assert.True(t, p6.HasValidAddr())
	assert.True(t, p6.IsIPv6())
	assert.False(t, p6.IsLeftZero())
	assert.Equal(t, uint64(1), p6.LeftForScrape())
	assert.Equal(t, v6, p6.Addr())
	assert.Equal(t, uint16(51413), p6.Port())
	assert.True(t, p6.IsConnectable())
	assert.Equal(t, net.ParseIP("2001:4860:4860::8888").To16(), p6.GetIP())

	// IPv4-mapped IPv6 unmaps to IPv4
	v4Mapped := netip.MustParseAddr("::ffff:1.2.3.4")
	pm := NewPeer(id, v4Mapped, 8080, false, PeerEvent_Started, model.SourceHTTP, 1700000002)
	assert.False(t, pm.IsIPv6())
	assert.Equal(t, netip.MustParseAddr("1.2.3.4"), pm.Addr())
	assert.Equal(t, uint16(8080), pm.Port())

	// Invalid addr
	pi := NewPeer(id, netip.Addr{}, 6881, false, PeerEvent_Started, model.SourceHTTP, 1700000003)
	assert.False(t, pi.HasValidAddr())
	assert.False(t, pi.IsIPv6())
	assert.False(t, pi.IsConnectable())
	assert.Nil(t, pi.GetIP())
	assert.Equal(t, uint16(0), pi.Port())
}

func TestIsConnectable(t *testing.T) {
	id := ToPeerKey("peer-connect-0000001")
	cases := []struct {
		name string
		ip   string
		port uint16
		want bool
	}{
		{"public v4", "1.1.1.1", 6881, true},
		{"public v6", "2606:4700:4700::1111", 6881, true},
		{"private v4", "192.168.1.10", 6881, false},
		{"loopback v4", "127.0.0.1", 6881, false},
		{"loopback v6", "::1", 6881, false},
		{"port 0", "1.1.1.1", 0, false},
		{"port 1", "1.1.1.1", 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPeer(id, netip.MustParseAddr(tc.ip), tc.port, false, PeerEvent_Started, model.SourceHTTP, 100)
			assert.Equal(t, tc.want, p.IsConnectable())
		})
	}
}

func TestResolvePeerAddr(t *testing.T) {
	client := net.ParseIP("9.9.9.9")

	// useAnnounceIP = true: ip -> ipv4 -> ipv6 -> clientIP
	addr, err := ResolvePeerAddr("1.1.1.1", "2.2.2.2", "2001:db8::1", client, true)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("1.1.1.1"), addr)

	addr, err = ResolvePeerAddr("", "2.2.2.2", "2001:db8::1", client, true)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("2.2.2.2"), addr)

	addr, err = ResolvePeerAddr("", "", "2001:db8::1", client, true)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("2001:db8::1"), addr)

	// v4-mapped v6 in ipv4 param is accepted and unmapped
	addr, err = ResolvePeerAddr("", "::ffff:3.3.3.3", "", client, true)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("3.3.3.3"), addr)

	// useAnnounceIP = false: ignores announced IPs, still validates ipv4/ipv6
	addr, err = ResolvePeerAddr("1.1.1.1", "2.2.2.2", "2001:db8::1", client, false)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("9.9.9.9"), addr)

	// Invalid family in ipv4 / ipv6
	_, err = ResolvePeerAddr("", "2001:db8::1", "", client, false)
	assert.Error(t, err)

	_, err = ResolvePeerAddr("", "", "1.2.3.4", client, false)
	assert.Error(t, err)

	_, err = ResolvePeerAddr("", "", "::ffff:1.2.3.4", client, false)
	assert.Error(t, err)
}

func TestPeersToCompact(t *testing.T) {
	// Empty
	v4, v6 := PeersToCompact(nil)
	assert.Empty(t, v4)
	assert.Empty(t, v6)

	// Mixed + invalid
	list := []Peer{
		NewPeer(ToPeerKey("p1"), netip.MustParseAddr("1.2.3.4"), 6881, false, PeerEvent_Started, model.SourceHTTP, 1),
		NewPeer(ToPeerKey("p2"), netip.MustParseAddr("2001:db8::1"), 51413, true, PeerEvent_Started, model.SourceUDP, 1),
		NewPeer(ToPeerKey("p3"), netip.Addr{}, 6881, false, PeerEvent_Started, model.SourceHTTP, 1),
		NewPeer(ToPeerKey("p4"), netip.MustParseAddr("5.6.7.8"), 8080, true, PeerEvent_Started, model.SourceHTTP, 1),
	}
	v4, v6 = PeersToCompact(list)
	require.Len(t, v4, 12)
	require.Len(t, v6, 18)
	assert.Equal(t, []byte{1, 2, 3, 4}, v4[0:4])
	assert.Equal(t, uint16(6881), binary.BigEndian.Uint16(v4[4:6]))
	assert.Equal(t, []byte{5, 6, 7, 8}, v4[6:10])
	assert.Equal(t, uint16(8080), binary.BigEndian.Uint16(v4[10:12]))
	assert.Equal(t, netip.MustParseAddr("2001:db8::1").AsSlice(), v6[0:16])
	assert.Equal(t, uint16(51413), binary.BigEndian.Uint16(v6[16:18]))
}

func TestToModelAndMarshalJSON(t *testing.T) {
	id := ToPeerKey("json-peer-0000000001")
	p := NewPeer(id, netip.MustParseAddr("8.8.4.4"), 6882, true, PeerEvent_Completed, model.SourceHTTP, 1700000123)

	m := p.ToModel()
	require.NotNil(t, m)
	assert.Equal(t, "json-peer-0000000001", m.ID)
	assert.Equal(t, "8.8.4.4", m.IP)
	assert.Equal(t, 6882, m.Port)

	raw, err := json.Marshal(p)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, "json-peer-0000000001", decoded["id"])
	assert.Equal(t, "8.8.4.4", decoded["ip"])
	assert.Equal(t, float64(6882), decoded["port"])
	assert.Equal(t, float64(0), decoded["left"])
	assert.Equal(t, float64(PeerEvent_Completed), decoded["event"])
	assert.Equal(t, float64(model.SourceHTTP), decoded["source"])
	assert.NotEmpty(t, decoded["lastSeen"])
	_, hasUA := decoded["userAgent"]
	assert.False(t, hasUA)

	detail := PeerDetail{Peer: p}
	raw, err = json.Marshal(detail)
	require.NoError(t, err)
	decoded = nil
	require.NoError(t, json.Unmarshal(raw, &decoded))
	_, hasUA = decoded["userAgent"]
	assert.False(t, hasUA)

	detail.UserAgent = "Transmission/4.0.5"
	raw, err = json.Marshal(detail)
	require.NoError(t, err)
	decoded = nil
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, "Transmission/4.0.5", decoded["userAgent"])
}

func TestParsePeerKeyAndInfoHash(t *testing.T) {
	valid := "01234567890123456789"

	pk, err := ParsePeerKey(valid)
	require.NoError(t, err)
	assert.Equal(t, valid, string(pk[:]))

	ih, err := ParseInfoHash(valid)
	require.NoError(t, err)
	assert.Equal(t, valid, string(ih[:]))

	for _, bad := range []string{"", "short", valid + "x"} {
		_, err = ParsePeerKey(bad)
		assert.ErrorIs(t, err, ErrInvalidPeerID)

		_, err = ParseInfoHash(bad)
		assert.ErrorIs(t, err, ErrInvalidInfoHash)
	}
}
