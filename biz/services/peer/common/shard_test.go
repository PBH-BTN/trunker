package common

import (
	"crypto/sha1"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShardIndex(t *testing.T) {
	assert.Equal(t, 0, ShardIndex([]byte("01234567890123456789"), 0))
	assert.Equal(t, 0, ShardIndex([]byte("01234567890123456789"), 1))
	assert.Equal(t, 0, ShardIndex(nil, 16))

	for _, n := range []int{2, 3, 7, 16, 64, 100, 256} {
		seen := make([]int, n)
		for i := 0; i < n*20; i++ {
			sum := sha1.Sum([]byte(fmt.Sprintf("torrent-%d", i)))
			idx := ShardIndex(sum[:], n)
			assert.GreaterOrEqual(t, idx, 0)
			assert.Less(t, idx, n)
			seen[idx]++
		}
		for shard, count := range seen {
			assert.Greater(t, count, 0, "shard %d of %d received no keys", shard, n)
		}
	}

	// Short key (< 8 bytes) works without panicking.
	idx := ShardIndex([]byte{0x01, 0x02, 0x03}, 16)
	assert.GreaterOrEqual(t, idx, 0)
	assert.Less(t, idx, 16)

	// Zero-alloc check.
	key := []byte("01234567890123456789")
	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		_ = ShardIndex(key, 256)
	}))
}
