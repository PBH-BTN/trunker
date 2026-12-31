package ban

import (
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
)

// IPFilter defines the interface for IP-based filtering.
// This abstraction allows platform-specific implementations:
// - Linux: XDP/eBPF kernel-level filtering (high performance)
// - macOS/Others: Application-level filtering (fallback)
type IPFilter interface {
	// AddIP adds an IP address to the blocklist.
	// Returns error if the operation fails.
	AddIP(ip net.IP) error

	// RemoveIP removes an IP address from the blocklist.
	RemoveIP(ip net.IP) error

	// TestIP checks if an IP address is blocked.
	// Returns true if the IP should be blocked.
	TestIP(ip net.IP) bool

	// TestAddr checks if a netip.Addr is blocked without allocating.
	TestAddr(addr netip.Addr) bool

	// IsKernelFiltered reports whether packets from blocked IPs are dropped in the kernel (XDP),
	// allowing application-layer request hot paths to skip redundant IP checks.
	IsKernelFiltered() bool

	// Clear removes all IPs from the blocklist.
	Clear() error

	// Close releases resources (detaches XDP programs, etc.).
	Close() error

	// Stats returns statistics about the filter.
	Stats() *IPFilterStats
}

// IPFilterStats contains statistics about IP filtering.
type IPFilterStats struct {
	// TotalIPs is the total number of blocked IPs.
	TotalIPs uint64

	// PacketsDropped is the number of packets dropped (XDP only).
	PacketsDropped uint64

	// PacketsAllowed is the number of packets allowed (XDP only).
	PacketsAllowed uint64

	// IsXDP indicates if XDP filtering is active.
	IsXDP bool

	// InterfaceName is the network interface name (XDP only).
	InterfaceName string
}

// fallbackIPFilter implements IPFilter using a lock-free copy-on-write
// map[netip.Addr]struct{} for zero-alloc, contention-free hot-path reads.
type fallbackIPFilter struct {
	mu      sync.Mutex
	blocked atomic.Pointer[map[netip.Addr]struct{}]
}

func newFallbackIPFilter() *fallbackIPFilter {
	return &fallbackIPFilter{}
}

func (f *fallbackIPFilter) AddIP(ip net.IP) error {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return ErrInvalidIP
	}
	addr = addr.Unmap()

	f.mu.Lock()
	defer f.mu.Unlock()

	old := f.blocked.Load()
	if old != nil {
		if _, exists := (*old)[addr]; exists {
			return nil
		}
	}
	oldLen := 0
	if old != nil {
		oldLen = len(*old)
	}
	next := make(map[netip.Addr]struct{}, oldLen+1)
	if old != nil {
		for k := range *old {
			next[k] = struct{}{}
		}
	}
	next[addr] = struct{}{}
	f.blocked.Store(&next)
	return nil
}

func (f *fallbackIPFilter) RemoveIP(ip net.IP) error {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return ErrInvalidIP
	}
	addr = addr.Unmap()

	f.mu.Lock()
	defer f.mu.Unlock()

	old := f.blocked.Load()
	if old == nil {
		return nil
	}
	if _, exists := (*old)[addr]; !exists {
		return nil
	}
	if len(*old) == 1 {
		f.blocked.Store(nil)
		return nil
	}
	next := make(map[netip.Addr]struct{}, len(*old)-1)
	for k := range *old {
		if k != addr {
			next[k] = struct{}{}
		}
	}
	f.blocked.Store(&next)
	return nil
}

func (f *fallbackIPFilter) TestAddr(addr netip.Addr) bool {
	m := f.blocked.Load()
	if m == nil || !addr.IsValid() {
		return false
	}
	_, blocked := (*m)[addr.Unmap()]
	return blocked
}

func (f *fallbackIPFilter) TestIP(ip net.IP) bool {
	m := f.blocked.Load()
	if m == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	_, blocked := (*m)[addr.Unmap()]
	return blocked
}

func (f *fallbackIPFilter) IsKernelFiltered() bool {
	return false
}

func (f *fallbackIPFilter) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked.Store(nil)
	return nil
}

func (f *fallbackIPFilter) Close() error {
	// No resources to release for fallback implementation
	return nil
}

func (f *fallbackIPFilter) Stats() *IPFilterStats {
	m := f.blocked.Load()
	var total uint64
	if m != nil {
		total = uint64(len(*m))
	}
	return &IPFilterStats{
		TotalIPs: total,
		IsXDP:    false,
	}
}