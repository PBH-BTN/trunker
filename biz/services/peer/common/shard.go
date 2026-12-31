package common

import "encoding/binary"

// ShardIndex maps a SHA-1 info_hash (or arbitrary key bytes) to [0, n) without allocating.
// Power-of-two shard counts use a bitwise mask; non-power-of-two counts fall back to modulo.
func ShardIndex(hashBytes []byte, n int) int {
	if n <= 1 {
		return 0
	}
	var h uint64
	if len(hashBytes) >= 8 {
		h = binary.LittleEndian.Uint64(hashBytes[:8])
	} else {
		for _, b := range hashBytes {
			h = (h << 8) | uint64(b)
		}
	}
	un := uint64(n)
	if un&(un-1) == 0 {
		return int(h & (un - 1))
	}
	return int(h % un)
}
