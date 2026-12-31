package ban

import (
	"errors"
	"net"
	"net/netip"
	"path/filepath"
)

var (
	ErrInvalidIP = errors.New("invalid IP address")
)

type banType int8

const (
	BanTypePeerId banType = iota
	BanTypeInfoHash
	BanTypeIP
)

type Manager struct {
	infoHash       *banItem
	peerId         *banItem
	ipFilter       IPFilter
	skipAppIPCheck bool
}

// NewBanManager creates a new ban manager with InfoHash and PeerID filtering.
func NewBanManager() *Manager {
	return NewBanManagerWithIP("")
}

// NewBanManagerWithIP creates a new ban manager with IP filtering support.
// ifaceName: network interface name for XDP (e.g., "eth0", "ens33").
// If empty, IP filtering will use application-level fallback (or XDP will be disabled).
func NewBanManagerWithIP(ifaceName string) *Manager {
	m, err := NewBanManagerInDir(".", ifaceName)
	if err != nil {
		panic(err)
	}
	return m
}

// NewBanManagerInDir creates a ban manager storing banInfoHash.dat and banPeerId.dat under dir.
func NewBanManagerInDir(dir, ifaceName string) (*Manager, error) {
	infoHash, err := newBanItem(filepath.Join(dir, "banInfoHash.dat"))
	if err != nil {
		return nil, err
	}
	peerId, err := newBanItem(filepath.Join(dir, "banPeerId.dat"))
	if err != nil {
		_ = infoHash.close()
		return nil, err
	}

	// Initialize IP filter (XDP on Linux, fallback on other platforms)
	ipFilter, err := NewIPFilter(ifaceName)
	if err != nil {
		_ = infoHash.close()
		_ = peerId.close()
		return nil, err
	}

	return &Manager{
		infoHash:       infoHash,
		peerId:         peerId,
		ipFilter:       ipFilter,
		skipAppIPCheck: ipFilter.IsKernelFiltered(),
	}, nil
}

func (b *Manager) getItem(targetType banType) *banItem {
	switch targetType {
	case BanTypePeerId:
		return b.peerId
	case BanTypeInfoHash:
		return b.infoHash
	default:
		panic("invalid ban type")
	}
}

func (b *Manager) AddBan(targetType banType, target string) error {
	return b.getItem(targetType).add(target)
}

func (b *Manager) Test(targetType banType, target string) bool {
	return b.getItem(targetType).testString(target)
}

func (b *Manager) Clear(targetType banType) {
	b.getItem(targetType).clear()
}

// AddIPBan adds an IP address to the blocklist.
func (b *Manager) AddIPBan(ip string) error {
	parsedIP := net.ParseIP(ip)
	if parsedIP == nil {
		return ErrInvalidIP
	}
	return b.ipFilter.AddIP(parsedIP)
}

// RemoveIPBan removes an IP address from the blocklist.
func (b *Manager) RemoveIPBan(ip string) error {
	parsedIP := net.ParseIP(ip)
	if parsedIP == nil {
		return ErrInvalidIP
	}
	return b.ipFilter.RemoveIP(parsedIP)
}

// TestIP checks if an IP address is blocked.
// Note: With XDP on Linux, blocked packets are dropped in the kernel; this method
// directly queries the underlying filter for testing and diagnostics.
func (b *Manager) TestIP(ip string) bool {
	parsedIP := net.ParseIP(ip)
	if parsedIP == nil {
		return false
	}
	return b.ipFilter.TestIP(parsedIP)
}

// TestIPAddr checks if a client net.IP is blocked on the request hot path.
// When XDP kernel filtering is active, application-layer IP checks are skipped entirely.
func (b *Manager) TestIPAddr(ip net.IP) bool {
	if b.skipAppIPCheck || len(ip) == 0 {
		return false
	}
	return b.ipFilter.TestIP(ip)
}

// TestNetipAddr checks if a client netip.Addr is blocked on the request hot path.
// When XDP kernel filtering is active, application-layer IP checks are skipped entirely.
func (b *Manager) TestNetipAddr(addr netip.Addr) bool {
	if b.skipAppIPCheck {
		return false
	}
	return b.ipFilter.TestAddr(addr)
}

// ClearIPBans removes all IP bans.
func (b *Manager) ClearIPBans() error {
	return b.ipFilter.Clear()
}

// GetIPFilterStats returns IP filter statistics.
func (b *Manager) GetIPFilterStats() *IPFilterStats {
	return b.ipFilter.Stats()
}

// Close releases resources (important for XDP programs and open ban list files).
func (b *Manager) Close() error {
	var firstErr error
	if b.ipFilter != nil {
		if err := b.ipFilter.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if b.infoHash != nil {
		if err := b.infoHash.close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if b.peerId != nil {
		if err := b.peerId.close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
