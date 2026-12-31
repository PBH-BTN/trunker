package model

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"net"
	"testing"

	"github.com/cilium/fake"
	"github.com/cristalhq/bencode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zhangyunhao116/fastrand"
)

func TestFastBencodeErrorResponse(t *testing.T) {
	for i := 0; i < 100; i++ {
		e := ErrorResponse{
			FailureReason: rand.Text(),
			Retry:         rand.Text()[:8],
			TrackerId:     rand.Text()[:10],
		}
		buf := bytes.NewBuffer(make([]byte, 0, 1024))
		assert.Nil(t, e.Bencode(buf))
		ref, err := bencode.Marshal(e)
		require.NoError(t, err)
		assert.Equal(t, string(ref), buf.String())
		assert.Equal(t, string(ref), string(e.AppendBencode(nil)))
	}

	// Empty TrackerId is omitted by AppendBencode/Bencode.
	e := ErrorResponse{FailureReason: "bad request", Retry: "never"}
	expected := "d14:failure reason11:bad request8:retry in5:nevere"
	assert.Equal(t, expected, string(e.AppendBencode(nil)))
	var buf bytes.Buffer
	require.NoError(t, e.Bencode(&buf))
	assert.Equal(t, expected, buf.String())
}

func ipv4Generator(num int) []byte {
	buf := make([]byte, 0, 6*num)
	port := make([]byte, 2)

	for i := 0; i < num; i++ {
		p := fastrand.Intn(65533)
		binary.BigEndian.PutUint16(port, uint16(p))
		buf = append(buf, net.ParseIP(fake.IP(fake.WithIPv4())).To4()...)
		buf = append(buf, port...)
	}
	return buf
}

func ipv6Generator(num int) []byte {
	buf := make([]byte, 0, 18*num)
	port := make([]byte, 2)
	for i := 0; i < num; i++ {
		p := fastrand.Intn(65533)
		binary.BigEndian.PutUint16(port, uint16(p))
		buf = append(buf, net.ParseIP(fake.IP(fake.WithIPv6())).To16()...)
		buf = append(buf, port...)
	}
	return buf
}

func peerListGenerator(num int) []*Peer {
	peers := make([]*Peer, num)
	for i := 0; i < num; i++ {
		var ip string
		if i%2 == 0 {
			ip = fake.IP(fake.WithIPv4())
		} else {
			ip = fake.IP(fake.WithIPv6())
		}
		peers[i] = &Peer{
			ID:   rand.Text()[:20],
			IP:   ip,
			Port: fastrand.Intn(65533) + 1,
		}
	}
	return peers
}

func TestFastBencodeAnnounceCompactResponse(t *testing.T) {
	for i := 0; i < 100; i++ {
		a := AnnounceCompactResponse{
			Interval:   int64(fastrand.Intn(2600)),
			Peers:      ipv4Generator(fastrand.Intn(40)),
			Peers6:     ipv6Generator(fastrand.Intn(40)),
			ExternalIp: string(net.ParseIP(fake.IP())),
			TrackerId:  "default",
			Complete:   fastrand.Intn(300),
			Incomplete: fastrand.Intn(300),
		}
		buf := bytes.NewBuffer(make([]byte, 0, 1024))
		assert.Nil(t, a.Bencode(buf))
		ref, err := bencode.Marshal(a)
		require.NoError(t, err)
		assert.Equal(t, string(ref), buf.String())
		assert.Equal(t, string(ref), string(a.AppendBencode(nil)))
	}

	// Empty peers and empty TrackerId.
	a := AnnounceCompactResponse{Interval: 1800, ExternalIp: "1234", Complete: 1, Incomplete: 2}
	expected := "d8:completei1e11:external ip4:123410:incompletei2e8:intervali1800e5:peers0:e"
	assert.Equal(t, expected, string(a.AppendBencode(nil)))
	var buf bytes.Buffer
	require.NoError(t, a.Bencode(&buf))
	assert.Equal(t, expected, buf.String())
}

func TestFastBencodeAnnounceBasicResponse(t *testing.T) {
	for i := 0; i < 100; i++ {
		a := AnnounceBasicResponse{
			Interval:   int64(fastrand.Intn(2600)),
			Peers:      peerListGenerator(fastrand.Intn(40)),
			ExternalIp: string(net.ParseIP(fake.IP())),
			TrackerId:  "default",
			Complete:   fastrand.Intn(300),
			Incomplete: fastrand.Intn(300),
		}
		buf := bytes.NewBuffer(make([]byte, 0, 4096))
		require.NoError(t, a.Bencode(buf))
		ref, err := bencode.Marshal(a)
		require.NoError(t, err)
		assert.Equal(t, string(ref), buf.String())
		assert.Equal(t, string(ref), string(a.AppendBencode(nil)))
	}

	// Empty peers and empty TrackerId.
	a := AnnounceBasicResponse{Interval: 1800, ExternalIp: "1234", Complete: 3, Incomplete: 4}
	expected := "d8:completei3e11:external ip4:123410:incompletei4e8:intervali1800e5:peerslee"
	assert.Equal(t, expected, string(a.AppendBencode(nil)))
	var buf bytes.Buffer
	require.NoError(t, a.Bencode(&buf))
	assert.Equal(t, expected, buf.String())
}

func TestFastBencodeZeroAlloc(t *testing.T) {
	errResp := &ErrorResponse{
		FailureReason: "bad request",
		Retry:         "never",
		TrackerId:     "default",
	}
	compactResp := &AnnounceCompactResponse{
		Interval:   1800,
		Peers:      ipv4Generator(20),
		Peers6:     ipv6Generator(10),
		ExternalIp: string(net.IPv4(1, 2, 3, 4).To4()),
		TrackerId:  "default",
		Complete:   10,
		Incomplete: 20,
	}
	basicResp := &AnnounceBasicResponse{
		Interval:   1800,
		Peers:      peerListGenerator(20),
		ExternalIp: string(net.IPv4(1, 2, 3, 4).To4()),
		TrackerId:  "default",
		Complete:   10,
		Incomplete: 20,
	}

	dst := make([]byte, 0, 8192)
	buf := bytes.NewBuffer(make([]byte, 0, 8192))

	// Warm up pool before measuring allocations.
	_ = errResp.Bencode(buf)
	buf.Reset()
	_ = compactResp.Bencode(buf)
	buf.Reset()
	_ = basicResp.Bencode(buf)
	buf.Reset()

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		dst = errResp.AppendBencode(dst[:0])
	}), "ErrorResponse.AppendBencode allocated")
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		dst = compactResp.AppendBencode(dst[:0])
	}), "AnnounceCompactResponse.AppendBencode allocated")
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		dst = basicResp.AppendBencode(dst[:0])
	}), "AnnounceBasicResponse.AppendBencode allocated")

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		_ = errResp.Bencode(buf)
		buf.Reset()
	}), "ErrorResponse.Bencode allocated")
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		_ = compactResp.Bencode(buf)
		buf.Reset()
	}), "AnnounceCompactResponse.Bencode allocated")
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		_ = basicResp.Bencode(buf)
		buf.Reset()
	}), "AnnounceBasicResponse.Bencode allocated")
}

// Benchmark for bencode.Marshal
func BenchmarkBencodeErrorMarshal(b *testing.B) {
	e := ErrorResponse{
		FailureReason: "bad request",
		Retry:         "never",
		TrackerId:     "default",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = bencode.Marshal(e)
	}
}

// Benchmark for cust marshal
func BenchmarkBencodeCustomMarshal(b *testing.B) {
	e := ErrorResponse{
		FailureReason: "bad request",
		Retry:         "never",
		TrackerId:     "default",
	}
	buf := bytes.NewBuffer(make([]byte, 0, 1024))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = e.Bencode(buf)
		buf.Reset()
	}
}

func BenchmarkAppendErrorBencode(b *testing.B) {
	e := ErrorResponse{
		FailureReason: "bad request",
		Retry:         "never",
		TrackerId:     "default",
	}
	dst := make([]byte, 0, 1024)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = e.AppendBencode(dst[:0])
	}
}

func BenchmarkBencodeAnnounceCompactResponse(b *testing.B) {
	a := AnnounceCompactResponse{
		Interval:   int64(fastrand.Intn(2600)),
		Peers:      ipv4Generator(25),
		Peers6:     ipv6Generator(25),
		ExternalIp: string(net.ParseIP(fake.IP())),
		TrackerId:  "default",
		Complete:   fastrand.Intn(300),
		Incomplete: fastrand.Intn(300),
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = bencode.Marshal(a)
	}
}

func BenchmarkCustomAnnounceCompactBencode(b *testing.B) {
	a := AnnounceCompactResponse{
		Interval:   int64(fastrand.Intn(2600)),
		Peers:      ipv4Generator(25),
		Peers6:     ipv6Generator(25),
		ExternalIp: string(net.ParseIP(fake.IP())),
		TrackerId:  "default",
		Complete:   fastrand.Intn(300),
		Incomplete: fastrand.Intn(300),
	}
	buf := bytes.NewBuffer(make([]byte, 0, 2048))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = a.Bencode(buf)
		buf.Reset()
	}
}

func BenchmarkAppendAnnounceCompactBencode(b *testing.B) {
	a := AnnounceCompactResponse{
		Interval:   int64(fastrand.Intn(2600)),
		Peers:      ipv4Generator(25),
		Peers6:     ipv6Generator(25),
		ExternalIp: string(net.ParseIP(fake.IP())),
		TrackerId:  "default",
		Complete:   fastrand.Intn(300),
		Incomplete: fastrand.Intn(300),
	}
	dst := make([]byte, 0, 2048)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = a.AppendBencode(dst[:0])
	}
}

func BenchmarkBencodeAnnounceBasicMarshal(b *testing.B) {
	a := AnnounceBasicResponse{
		Interval:   int64(fastrand.Intn(2600)),
		Peers:      peerListGenerator(50),
		ExternalIp: string(net.ParseIP(fake.IP())),
		TrackerId:  "default",
		Complete:   fastrand.Intn(300),
		Incomplete: fastrand.Intn(300),
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = bencode.Marshal(a)
	}
}

func BenchmarkAppendAnnounceBasicBencode(b *testing.B) {
	a := AnnounceBasicResponse{
		Interval:   int64(fastrand.Intn(2600)),
		Peers:      peerListGenerator(50),
		ExternalIp: string(net.ParseIP(fake.IP())),
		TrackerId:  "default",
		Complete:   fastrand.Intn(300),
		Incomplete: fastrand.Intn(300),
	}
	dst := make([]byte, 0, 8192)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = a.AppendBencode(dst[:0])
	}
}
