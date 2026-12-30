package mux_local

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DataDog/zstd"
	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/biz/services/peer/local"
	"github.com/PBH-BTN/trunker/biz/services/peer/rpc"
	"github.com/PBH-BTN/trunker/kitex_gen/pbh/btn/trunker"
	"github.com/PBH-BTN/trunker/utils/conv"
	"github.com/bytedance/gopkg/util/logger"
	"github.com/cloudwego/frugal"
	"github.com/gofrs/flock"
	pool "github.com/libp2p/go-buffer-pool"
	"github.com/xxjwxc/gowp/workpool"
)

const writeFileThread = 10

func (m *MuxLocalManager) LoadFromPersist() {
	if !config.AppConfig.Tracker.Memory.EnablePersist {
		logger.Infof("persist not enabled, skip...")
		return
	}
	files, _ := filepath.Glob(config.AppConfig.Tracker.Memory.PersistFile + ".*")
	count := atomic.Int64{}
	expired := atomic.Int64{}
	logger.Infof("start to load peers from persist, shard %d", len(files))
	wg := sync.WaitGroup{}
	for _, fileName := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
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
			reader := bufio.NewReader(file)
			defer func() {
				_ = file.Close()
			}()

			now := time.Now()
			data := pool.Get(400)
			defer pool.Put(data)
			raminBuf := pool.Get(400)
			defer pool.Put(raminBuf)
			decompressBuf := pool.Get(400)
			defer pool.Put(decompressBuf)
			var size uint32
			for {
				// Decode data length
				if err := binary.Read(reader, binary.LittleEndian, &size); err != nil {
					if err == io.EOF || strings.Contains(err.Error(), "EOF") { // end of file
						break
					}
					logger.Errorf("Failed to decode data length:%s", err.Error())
					return
				}
				if size == 0 {
					logger.Error("data length is 0, stop loading from data")
					break
				}
				data = data[:size]
				if readCount, err := reader.Read(data); err != nil {
					logger.Errorf("Failed to read data:%s", err.Error())
					return
				} else if uint32(readCount) != size {
					// read more
					remain := size - uint32(readCount)
					for remain > 0 {
						raminBuf = raminBuf[:remain]
						n, err := reader.Read(raminBuf)
						if err != nil {
							logger.Errorf("Failed to read remain data from %s :%s ", fileName, err.Error())
							return
						}
						remain -= uint32(n)
						data = append(data[0:readCount], raminBuf...)
					}
				}
				n, err := zstd.DecompressInto(decompressBuf, data)
				if err != nil {
					logger.Errorf("Failed to decompress data:%s", err.Error())
					break
				}

				pbStruct := trunker.Store{}
				if _, err = frugal.DecodeObject(decompressBuf[:n], &pbStruct); err != nil {
					logger.Errorf("Failed to decode peer:%s", err.Error())
					break
				}
				if pbStruct.Peer == nil || len(pbStruct.InfoHash) != len(common.InfoHash{}) || len(pbStruct.Peer.Id) != len(common.PeerKey{}) {
					logger.Warnf("skip invalid persisted peer entry: infoHashLen=%d hasPeer=%v", len(pbStruct.InfoHash), pbStruct.Peer != nil)
					continue
				}
				lastSeen := time.Unix(pbStruct.Peer.LastSeen, 0)
				if lastSeen.Add(time.Duration(config.AppConfig.Tracker.TTL) * time.Second).Before(now) {
					expired.Add(1)
					continue
				}
				detail := rpc.PeerIDLToDetail(pbStruct.Peer)
				m.pickWorker(conv.UnsafeStringToBytes(pbStruct.InfoHash)).DirectStoreWithUA(pbStruct.InfoHash, detail.Peer, detail.UserAgent)
				count.Add(1)
			}
		}()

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
	count := atomic.Int64{}
	wp := workpool.New(writeFileThread)
	for i, manager := range m.localList {
		fileName := fmt.Sprintf("%s.%d", config.AppConfig.Tracker.Memory.PersistFile, i)
		wp.Do(func() error {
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
			writer := bufio.NewWriter(file)
			manager.RangeMap(func(infoHash common.InfoHash, value *local.InfoHashRoot) bool {
				ihStr := string(infoHash[:])
				value.Range(func(_ common.PeerKey, value common.Peer, ua string) bool {
					obj := trunker.Store{
						InfoHash: ihStr,
						Peer: rpc.PeerDetailToIDL(common.PeerDetail{
							Peer:      value,
							UserAgent: ua,
						}),
					}
					n := frugal.EncodedSize(obj)
					data := pool.Get(n)
					defer pool.Put(data)
					n, err = frugal.EncodeObject(data, nil, obj)
					if err != nil {
						logger.Error("failed to marshal to thrift:", err.Error())
						return true
					}
					compressBuf := pool.Get(zstd.CompressBound(n))
					defer pool.Put(compressBuf)
					c, err := zstd.CompressLevel(compressBuf, data[:n], 10)
					if err != nil {
						logger.Error("Failed to compress data:", err.Error())
						return false
					}
					// Encode data length
					if err = binary.Write(writer, binary.LittleEndian, uint32(len(c))); err != nil {
						logger.Error("Failed to write data length:", err.Error())
						return true
					}
					if _, err = writer.Write(c); err != nil {
						logger.Error("Failed to write data:", err.Error())
						return false
					}
					count.Add(1)
					return true
				})
				return true
			})
			err = writer.Flush()
			if err != nil {
				logger.Error("flush writer error:", err.Error())
			}
			err = file.Close()
			if err != nil {
				logger.Errorf("close file error:%s", err.Error())
			}
			return err
		})
	}
	if err := wp.Wait(); err != nil {
		logger.Error("store to persist error:", err.Error())
		return
	}

	logger.Infof("store to persist done. %d peers stored", count.Load())
}
