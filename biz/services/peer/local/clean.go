package local

import (
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
)

func (m *Manager) Clean() int64 {
	now := time.Now().Unix()
	var ttl int64
	if config.AppConfig != nil {
		ttl = config.AppConfig.Tracker.TTL
	}
	expireBefore := now - ttl
	disableUA := common.DisableSaveUA()

	m.mu.RLock()
	roots := make([]*InfoHashRoot, 0, len(m.infoHashMap))
	for _, root := range m.infoHashMap {
		roots = append(roots, root)
	}
	m.mu.RUnlock()

	var cleaned int64
	var emptyRoots []*InfoHashRoot
	var zeroUA common.UAHandle
	for _, root := range roots {
		root.mu.Lock()
		if root.deleted {
			root.mu.Unlock()
			continue
		}
		if disableUA && root.uas != nil {
			root.uas = nil
		}
		if root.lastClean+ttl > now {
			root.mu.Unlock()
			continue
		}
		for j := 0; j < len(root.peers); {
			if int64(root.peers[j].LastSeen) < expireBefore {
				root.removeAtLocked(int32(j))
				cleaned++
				continue
			}
			j++
		}
		if len(root.peers) == 0 {
			root.uas = nil
			emptyRoots = append(emptyRoots, root)
		} else if cap(root.peers) > 64 && len(root.peers)*4 < cap(root.peers) {
			shrunk := make([]common.Peer, len(root.peers))
			copy(shrunk, root.peers)
			root.peers = shrunk
			if len(root.uas) > 0 {
				hasUA := false
				for _, h := range root.uas {
					if h != zeroUA {
						hasUA = true
						break
					}
				}
				if !hasUA {
					root.uas = nil
				} else {
					shrunkUA := make([]common.UAHandle, len(root.uas))
					copy(shrunkUA, root.uas)
					root.uas = shrunkUA
				}
			}
		}
		root.lastClean = now
		root.mu.Unlock()
	}

	if len(emptyRoots) > 0 {
		m.mu.Lock()
		for _, target := range emptyRoots {
			r, ok := m.infoHashMap[target.infoHash]
			if !ok || r != target {
				continue
			}
			r.mu.Lock()
			if len(r.peers) == 0 {
				r.deleted = true
				delete(m.infoHashMap, target.infoHash)
			}
			r.mu.Unlock()
		}
		m.mu.Unlock()
	}

	return cleaned
}
