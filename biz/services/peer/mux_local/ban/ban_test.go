package ban

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeKey20(prefix string, n int) string {
	return fmt.Sprintf("%-10s%010d", prefix, n)[:20]
}

func TestBanItemExactSetAndPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "banInfoHash.dat")

	item, err := newBanItem(path)
	require.NoError(t, err)

	// Empty set returns false and rejects invalid length on add.
	assert.False(t, item.testString(makeKey20("ih", 1)))
	assert.False(t, item.testString("short"))
	assert.ErrorIs(t, item.add("short"), ErrInvalidBanTargetLength)

	// Add 1000 entries and verify zero false negatives and zero false positives.
	const total = 1000
	for i := 0; i < total; i++ {
		require.NoError(t, item.add(makeKey20("banned", i)))
	}
	// Duplicate add is idempotent and does not append another line.
	require.NoError(t, item.add(makeKey20("banned", 0)))
	assert.Equal(t, total, item.count())

	for i := 0; i < total; i++ {
		assert.True(t, item.testString(makeKey20("banned", i)))
		assert.False(t, item.testString(makeKey20("clean", i)), "exact set must have zero false positives")
	}
	require.NoError(t, item.close())

	// Verify file has exact line count (deduplicated) and reload preserves all 1000 entries
	// with zero false positives (unlike the previous BloomFilter cap=32 restart bug).
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	assert.Len(t, lines, total)

	reloaded, err := newBanItem(path)
	require.NoError(t, err)
	defer func() { _ = reloaded.close() }()

	assert.Equal(t, total, reloaded.count())
	for i := 0; i < total; i++ {
		assert.True(t, reloaded.testString(makeKey20("banned", i)))
		assert.False(t, reloaded.testString(makeKey20("clean", i)))
	}

	// Clear wipes both memory and disk file.
	reloaded.clear()
	assert.Equal(t, 0, reloaded.count())
	assert.False(t, reloaded.testString(makeKey20("banned", 0)))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Zero(t, info.Size())
}

func TestBanItemConcurrentReadWrite(t *testing.T) {
	dir := t.TempDir()
	item, err := newBanItem(filepath.Join(dir, "banPeerId.dat"))
	require.NoError(t, err)
	defer func() { _ = item.close() }()

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Concurrent lock-free readers
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			k := makeKey20("peer", id)
			for {
				select {
				case <-stop:
					return
				default:
					_ = item.testString(k)
				}
			}
		}(r)
	}

	// Concurrent writers
	for i := 0; i < 64; i++ {
		require.NoError(t, item.add(makeKey20("peer", i)))
	}
	item.clear()
	require.NoError(t, item.add(makeKey20("peer", 999)))

	close(stop)
	wg.Wait()

	assert.Equal(t, 1, item.count())
	assert.True(t, item.testString(makeKey20("peer", 999)))
}

func TestFallbackIPFilterCoW(t *testing.T) {
	f := newFallbackIPFilter()
	assert.False(t, f.IsKernelFiltered())
	assert.Equal(t, uint64(0), f.Stats().TotalIPs)

	v4Short := net.IPv4(203, 0, 113, 5).To4()
	v4Mapped := net.ParseIP("203.0.113.5") // 16-byte v4-in-v6 slice
	v6 := net.ParseIP("2001:db8::42")

	require.NoError(t, f.AddIP(v4Short))
	require.NoError(t, f.AddIP(v4Mapped)) // same IP after Unmap()
	require.NoError(t, f.AddIP(v6))
	assert.Equal(t, uint64(2), f.Stats().TotalIPs)

	// IPv4 and IPv4-mapped IPv6 match identically.
	assert.True(t, f.TestIP(v4Short))
	assert.True(t, f.TestIP(v4Mapped))
	assert.True(t, f.TestAddr(netip.MustParseAddr("203.0.113.5")))
	assert.True(t, f.TestAddr(netip.MustParseAddr("::ffff:203.0.113.5")))
	assert.True(t, f.TestIP(v6))
	assert.True(t, f.TestAddr(netip.MustParseAddr("2001:db8::42")))
	assert.False(t, f.TestIP(net.IPv4(1, 2, 3, 4).To4()))
	assert.False(t, f.TestAddr(netip.Addr{}))

	require.NoError(t, f.RemoveIP(v4Mapped))
	assert.False(t, f.TestIP(v4Short))
	assert.Equal(t, uint64(1), f.Stats().TotalIPs)

	require.NoError(t, f.Clear())
	assert.False(t, f.TestIP(v6))
	assert.Equal(t, uint64(0), f.Stats().TotalIPs)
}

type stubKernelIPFilter struct {
	testCalls atomic.Int64
}

func (s *stubKernelIPFilter) AddIP(net.IP) error          { return nil }
func (s *stubKernelIPFilter) RemoveIP(net.IP) error       { return nil }
func (s *stubKernelIPFilter) Clear() error                { return nil }
func (s *stubKernelIPFilter) Close() error                { return nil }
func (s *stubKernelIPFilter) IsKernelFiltered() bool      { return true }
func (s *stubKernelIPFilter) Stats() *IPFilterStats       { return &IPFilterStats{IsXDP: true} }
func (s *stubKernelIPFilter) TestAddr(netip.Addr) bool    { s.testCalls.Add(1); return true }
func (s *stubKernelIPFilter) TestIP(net.IP) bool          { s.testCalls.Add(1); return true }

func TestManagerSkipsAppIPCheckUnderXDP(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewBanManagerInDir(dir, "")
	require.NoError(t, err)
	defer func() { _ = mgr.Close() }()

	stub := &stubKernelIPFilter{}
	mgr.ipFilter = stub
	mgr.skipAppIPCheck = stub.IsKernelFiltered()

	// Request hot-path checks must skip underlying filter completely under XDP.
	assert.False(t, mgr.TestIPAddr(net.IPv4(1, 2, 3, 4).To4()))
	assert.False(t, mgr.TestNetipAddr(netip.MustParseAddr("1.2.3.4")))
	assert.Equal(t, int64(0), stub.testCalls.Load(), "XDP mode must skip app-layer IP check")

	// Diagnostic TestIP still queries underlying filter.
	assert.True(t, mgr.TestIP("1.2.3.4"))
	assert.Equal(t, int64(1), stub.testCalls.Load())
}

func TestBanZeroAlloc(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewBanManagerInDir(dir, "")
	require.NoError(t, err)
	defer func() { _ = mgr.Close() }()

	ihBanned := makeKey20("banih", 1)
	ihClean := makeKey20("clean", 1)
	ipBanned := net.IPv4(198, 51, 100, 9).To4()
	ipClean := net.IPv4(198, 51, 100, 10).To4()
	addrClean := netip.MustParseAddr("198.51.100.10")

	// Empty fast path: 0 allocs.
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		_ = mgr.Test(BanTypeInfoHash, ihClean)
		_ = mgr.Test(BanTypePeerId, ihClean)
		_ = mgr.TestIPAddr(ipClean)
		_ = mgr.TestNetipAddr(addrClean)
	}), "empty ban check allocated")

	require.NoError(t, mgr.AddBan(BanTypeInfoHash, ihBanned))
	require.NoError(t, mgr.AddIPBan("198.51.100.9"))

	// Populated path: 0 allocs for both hit and miss.
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		_ = mgr.Test(BanTypeInfoHash, ihBanned)
		_ = mgr.Test(BanTypeInfoHash, ihClean)
		_ = mgr.TestIPAddr(ipBanned)
		_ = mgr.TestIPAddr(ipClean)
		_ = mgr.TestNetipAddr(addrClean)
	}), "populated ban check allocated")
}

func BenchmarkBanTestEmpty(b *testing.B) {
	mgr, err := NewBanManagerInDir(b.TempDir(), "")
	require.NoError(b, err)
	defer func() { _ = mgr.Close() }()

	ih := makeKey20("clean", 1)
	ip := net.IPv4(198, 51, 100, 10).To4()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = mgr.Test(BanTypeInfoHash, ih)
		_ = mgr.Test(BanTypePeerId, ih)
		_ = mgr.TestIPAddr(ip)
	}
}

func BenchmarkBanTestPopulated(b *testing.B) {
	dir := b.TempDir()
	var ihBuf, pidBuf strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&ihBuf, "%x\n", makeKey20("banih", i))
		fmt.Fprintf(&pidBuf, "%x\n", makeKey20("banid", i))
	}
	require.NoError(b, os.WriteFile(filepath.Join(dir, "banInfoHash.dat"), []byte(ihBuf.String()), 0644))
	require.NoError(b, os.WriteFile(filepath.Join(dir, "banPeerId.dat"), []byte(pidBuf.String()), 0644))

	mgr, err := NewBanManagerInDir(dir, "")
	require.NoError(b, err)
	defer func() { _ = mgr.Close() }()

	for i := 0; i < 100; i++ {
		require.NoError(b, mgr.AddIPBan(fmt.Sprintf("198.51.100.%d", i+1)))
	}

	ih := makeKey20("clean", 1)
	ip := net.IPv4(203, 0, 113, 10).To4()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = mgr.Test(BanTypeInfoHash, ih)
		_ = mgr.Test(BanTypePeerId, ih)
		_ = mgr.TestIPAddr(ip)
	}
}
