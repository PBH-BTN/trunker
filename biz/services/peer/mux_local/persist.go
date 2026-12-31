package mux_local

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DataDog/zstd"
	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/biz/services/peer/local"
	"github.com/bytedance/gopkg/util/logger"
	"github.com/gofrs/flock"
	"github.com/xxjwxc/gowp/workpool"
)

const (
	writeFileThread   = 10
	persistZstdLevel  = 3
	persistIOBufSize  = 64 * 1024
	persistTorrentHdr = 24 // 20B info_hash + 4B peer count (LE)
	persistPeerHdr    = 47 // 20B peer_id + 18B compact + 4B lastSeen + 1B flags + 1B event + 1B source + 2B uaLen
)

// persistMagic identifies the v2 whole-file streaming zstd binary snapshot format.
var persistMagic = [4]byte{'T', 'R', 'K', '2'}

func (m *MuxLocalManager) LoadFromPersist() {
	if !config.AppConfig.Tracker.Memory.EnablePersist {
		logger.Infof("persist not enabled, skip...")
		return
	}
	files, _ := filepath.Glob(config.AppConfig.Tracker.Memory.PersistFile + ".*")
	count := atomic.Int64{}
	expired := atomic.Int64{}
	logger.Infof("start to load peers from persist, shard %d", len(files))

	nowUnix := time.Now().Unix()
	ttl := config.AppConfig.Tracker.TTL
	disableUA := common.DisableSaveUA()

	wg := sync.WaitGroup{}
	for _, fileName := range files {
		wg.Add(1)
		go func(fileName string) {
			defer wg.Done()
			m.loadPersistFile(fileName, nowUnix, ttl, disableUA, &count, &expired)
		}(fileName)
	}
	wg.Wait()
	for _, file := range files {
		err := os.Remove(file)
		if err != nil {
			logger.Errorf("remove file error:%s", err.Error())
		}
	}
	logger.Infof("load from persist done. %d peers loaded, %d peers expired", count.Load(), expired.Load())
}

func (m *MuxLocalManager) loadPersistFile(fileName string, nowUnix, ttl int64, disableUA bool, count, expired *atomic.Int64) {
	lock := flock.New(fileName)
	ok, err := lock.TryRLock()
	if err != nil {
		logger.Errorf("failed to obtain read lock: %s", err.Error())
		return
	}
	if !ok {
		logger.Warnf("file %s is writing, skip", fileName)
		return
	}
	defer func() {
		_ = lock.Unlock()
	}()

	file, err := os.OpenFile(fileName, os.O_RDONLY, 0644)
	if err != nil {
		logger.Errorf("open file error:%s", err.Error())
		return
	}
	defer func() {
		_ = file.Close()
	}()

	br := bufio.NewReaderSize(file, persistIOBufSize)
	var magic [4]byte
	if _, err := io.ReadFull(br, magic[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return
		}
		logger.Errorf("failed to read persist header from %s: %s", fileName, err.Error())
		return
	}
	if magic != persistMagic {
		logger.Warnf("skip unsupported or legacy persist file %s", fileName)
		return
	}

	zr := zstd.NewReader(br)
	defer func() {
		_ = zr.Close()
	}()
	zbr := bufio.NewReaderSize(zr, persistIOBufSize)

	var (
		ihHdr   [persistTorrentHdr]byte
		peerHdr [persistPeerHdr]byte
		uaBuf   [common.MaxUALength]byte
	)
	for {
		if _, err := io.ReadFull(zbr, ihHdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			logger.Errorf("failed to read torrent header from %s: %s", fileName, err.Error())
			return
		}
		ihStr := string(ihHdr[:20])
		peerCount := binary.LittleEndian.Uint32(ihHdr[20:24])
		worker := m.pickWorker(ihHdr[:20])

		for j := uint32(0); j < peerCount; j++ {
			if _, err := io.ReadFull(zbr, peerHdr[:]); err != nil {
				logger.Errorf("failed to read peer record from %s: %s", fileName, err.Error())
				return
			}
			uaLen := int(binary.LittleEndian.Uint16(peerHdr[45:47]))
			if uaLen > common.MaxUALength {
				logger.Errorf("invalid persisted UA length %d in %s", uaLen, fileName)
				return
			}
			var ua string
			if uaLen > 0 {
				if _, err := io.ReadFull(zbr, uaBuf[:uaLen]); err != nil {
					logger.Errorf("failed to read peer UA from %s: %s", fileName, err.Error())
					return
				}
				if !disableUA {
					ua = string(uaBuf[:uaLen])
				}
			}

			lastSeen := binary.LittleEndian.Uint32(peerHdr[38:42])
			if int64(lastSeen)+ttl < nowUnix {
				expired.Add(1)
				continue
			}

			p := common.Peer{
				LastSeen: lastSeen,
				Flags:    peerHdr[42],
				Event:    common.PeerEvent(int8(peerHdr[43])),
				Source:   model.Source(int8(peerHdr[44])),
			}
			copy(p.ID[:], peerHdr[0:20])
			copy(p.Compact[:], peerHdr[20:38])

			worker.DirectStoreWithUA(ihStr, p, ua)
			count.Add(1)
		}
	}
}

func (m *MuxLocalManager) StoreToPersist() {
	if !config.AppConfig.Tracker.Memory.EnablePersist {
		logger.Infof("persist not enabled, skip...")
		return
	}
	logger.Infof("start to store peers to persist")
	// Ensure the directory exists
	dir := filepath.Dir(config.AppConfig.Tracker.Memory.PersistFile)
	if err := os.MkdirAll(dir, 0755); err != nil {
		logger.Errorf("failed to create persist directory: %s", err.Error())
		return
	}
	disableUA := common.DisableSaveUA()
	count := atomic.Int64{}
	wp := workpool.New(writeFileThread)
	for i, manager := range m.localList {
		fileName := fmt.Sprintf("%s.%d", config.AppConfig.Tracker.Memory.PersistFile, i)
		mgr := manager
		wp.Do(func() error {
			return storeShardToPersist(fileName, mgr, disableUA, &count)
		})
	}
	if err := wp.Wait(); err != nil {
		logger.Error("store to persist error:", err.Error())
		return
	}

	logger.Infof("store to persist done. %d peers stored", count.Load())
}

func storeShardToPersist(fileName string, manager *local.Manager, disableUA bool, count *atomic.Int64) error {
	lock := flock.New(fileName)
	if err := lock.Lock(); err != nil {
		logger.Errorf("failed to obtain write lock: %s", err.Error())
		return err
	}
	defer func() {
		_ = lock.Unlock()
	}()

	file, err := os.OpenFile(fileName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		logger.Error("open file error:", err.Error())
		return err
	}

	bw := bufio.NewWriterSize(file, persistIOBufSize)
	if _, err := bw.Write(persistMagic[:]); err != nil {
		_ = file.Close()
		logger.Error("write persist header error:", err.Error())
		return err
	}

	zw := zstd.NewWriterLevel(bw, persistZstdLevel)
	zbw := bufio.NewWriterSize(zw, persistIOBufSize)

	var (
		ihHdr    [persistTorrentHdr]byte
		peerHdr  [persistPeerHdr]byte
		writeErr error
	)
	manager.RangeMap(func(infoHash common.InfoHash, root *local.InfoHashRoot) bool {
		details := root.SnapshotPeerDetails()
		if len(details) == 0 {
			return true
		}
		copy(ihHdr[:20], infoHash[:])
		binary.LittleEndian.PutUint32(ihHdr[20:24], uint32(len(details)))
		if _, err := zbw.Write(ihHdr[:]); err != nil {
			writeErr = err
			return false
		}
		for idx := range details {
			d := &details[idx]
			copy(peerHdr[0:20], d.ID[:])
			copy(peerHdr[20:38], d.Compact[:])
			binary.LittleEndian.PutUint32(peerHdr[38:42], d.LastSeen)
			peerHdr[42] = d.Flags
			peerHdr[43] = byte(d.Event)
			peerHdr[44] = byte(d.Source)

			ua := ""
			if !disableUA && d.UserAgent != "" {
				ua = common.TruncateUA(d.UserAgent)
			}
			binary.LittleEndian.PutUint16(peerHdr[45:47], uint16(len(ua)))

			if _, err := zbw.Write(peerHdr[:]); err != nil {
				writeErr = err
				return false
			}
			if len(ua) > 0 {
				if _, err := zbw.WriteString(ua); err != nil {
					writeErr = err
					return false
				}
			}
			count.Add(1)
		}
		return true
	})

	if writeErr != nil {
		_ = zw.Close()
		_ = file.Close()
		logger.Error("failed to write persist stream:", writeErr.Error())
		return writeErr
	}
	if err := zbw.Flush(); err != nil {
		_ = zw.Close()
		_ = file.Close()
		logger.Error("flush zstd buffer error:", err.Error())
		return err
	}
	if err := zw.Close(); err != nil {
		_ = file.Close()
		logger.Error("close zstd writer error:", err.Error())
		return err
	}
	if err := bw.Flush(); err != nil {
		_ = file.Close()
		logger.Error("flush writer error:", err.Error())
		return err
	}
	if err := file.Close(); err != nil {
		logger.Errorf("close file error:%s", err.Error())
		return err
	}
	return nil
}
