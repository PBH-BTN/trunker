package ban

import (
	"bufio"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"github.com/bytedance/gopkg/util/logger"
	"github.com/cloudwego/hertz/pkg/common/hlog"
)

const banKeyLen = 20

// banKey is a pointer-free 20-byte key (info_hash or peer_id) so map[banKey]struct{}
// buckets are noscan for GC and lookups require zero allocations.
type banKey [banKeyLen]byte

var ErrInvalidBanTargetLength = errors.New("invalid ban target length")

type banItem struct {
	mu    sync.Mutex
	set   atomic.Pointer[map[banKey]struct{}]
	store *os.File
}

func newBanItem(storeName string) (*banItem, error) {
	store, err := os.OpenFile(storeName, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	loaded := make(map[banKey]struct{})
	scanner := bufio.NewScanner(store)
	for scanner.Scan() {
		raw := scanner.Text()
		decoded, err := hex.DecodeString(raw)
		if err != nil {
			logger.Error("decode string error: ", err.Error())
			continue
		}
		if len(decoded) == banKeyLen {
			var k banKey
			copy(k[:], decoded)
			loaded[k] = struct{}{}
		} else {
			logger.Errorf("decode string length error: %d,raw:%s", len(decoded), raw)
		}
	}
	if err := scanner.Err(); err != nil {
		_ = store.Close()
		return nil, err
	}

	item := &banItem{store: store}
	if len(loaded) > 0 {
		item.set.Store(&loaded)
	}
	return item, nil
}

func (i *banItem) testString(target string) bool {
	m := i.set.Load()
	if m == nil || len(target) != banKeyLen {
		return false
	}
	var k banKey
	copy(k[:], target)
	_, ok := (*m)[k]
	return ok
}

func (i *banItem) clear() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.set.Store(nil)
	if i.store != nil {
		_ = i.store.Truncate(0)
		_, _ = i.store.Seek(0, io.SeekStart)
	}
}

func (i *banItem) add(target string) error {
	if len(target) != banKeyLen {
		return ErrInvalidBanTargetLength
	}
	var k banKey
	copy(k[:], target)

	i.mu.Lock()
	defer i.mu.Unlock()

	old := i.set.Load()
	if old != nil {
		if _, exists := (*old)[k]; exists {
			return nil
		}
	}

	if i.store != nil {
		var line [banKeyLen*2 + 1]byte
		hex.Encode(line[:banKeyLen*2], k[:])
		line[banKeyLen*2] = '\n'
		if _, err := i.store.Write(line[:]); err != nil {
			hlog.Errorf("write ban list error: %s", err.Error())
			return err
		}
		if err := i.store.Sync(); err != nil {
			hlog.Errorf("sync ban list error: %s", err.Error())
			return err
		}
	}

	oldLen := 0
	if old != nil {
		oldLen = len(*old)
	}
	next := make(map[banKey]struct{}, oldLen+1)
	if old != nil {
		for existing := range *old {
			next[existing] = struct{}{}
		}
	}
	next[k] = struct{}{}
	i.set.Store(&next)
	return nil
}

func (i *banItem) count() int {
	m := i.set.Load()
	if m == nil {
		return 0
	}
	return len(*m)
}

func (i *banItem) close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.store != nil {
		err := i.store.Close()
		i.store = nil
		return err
	}
	return nil
}
