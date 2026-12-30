package common

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTruncateUA(t *testing.T) {
	assert.Equal(t, "", TruncateUA(""))
	assert.Equal(t, "", TruncateUABytes(nil))
	assert.Equal(t, "", TruncateUABytes([]byte{}))

	short := "qBittorrent/5.0.0"
	assert.Equal(t, short, TruncateUA(short))
	assert.Equal(t, short, TruncateUABytes([]byte(short)))

	longASCII := strings.Repeat("a", MaxUALength+50)
	gotASCII := TruncateUA(longASCII)
	assert.Len(t, gotASCII, MaxUALength)
	assert.Equal(t, gotASCII, TruncateUABytes([]byte(longASCII)))

	// Place a 4-byte UTF-8 rune spanning the MaxUALength boundary (bytes 254..257).
	prefix := strings.Repeat("x", MaxUALength-2)
	withRune := prefix + "😀tail"
	gotUTF8 := TruncateUA(withRune)
	assert.True(t, utf8.ValidString(gotUTF8))
	assert.Equal(t, prefix, gotUTF8)
	assert.Equal(t, prefix, TruncateUABytes([]byte(withRune)))
}

func TestMakeUAAndUAValue(t *testing.T) {
	var zero UAHandle
	assert.Equal(t, zero, MakeUA(""))
	assert.Equal(t, "", UAValue(zero))

	h1 := MakeUA("ClientA/1.0")
	h2 := MakeUA("ClientA/1.0")
	assert.NotEqual(t, zero, h1)
	assert.Equal(t, h1, h2)
	assert.Equal(t, "ClientA/1.0", UAValue(h1))

	long := strings.Repeat("z", MaxUALength+20)
	lh := MakeUA(long)
	assert.Equal(t, strings.Repeat("z", MaxUALength), UAValue(lh))
	assert.Equal(t, lh, MakeUA(strings.Repeat("z", MaxUALength)))
}

func TestMakeUA_HighCardinality(t *testing.T) {
	const total = 70000 // exceeds old 65535 cap
	handles := make([]UAHandle, total)
	for i := 0; i < total; i++ {
		handles[i] = MakeUA(fmt.Sprintf("RandomClient/%d", i))
	}
	for i := 0; i < total; i++ {
		require.Equal(t, fmt.Sprintf("RandomClient/%d", i), UAValue(handles[i]))
	}
}

func TestMakeUA_Concurrent(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ua := fmt.Sprintf("UA-%d", (gid*17+i)%64)
				h := MakeUA(ua)
				assert.Equal(t, ua, UAValue(h))
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkMakeUAHit(b *testing.B) {
	ua := "qBittorrent/5.0.4"
	expected := MakeUA(ua)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if h := MakeUA(ua); h != expected {
			b.Fatal("unexpected handle mismatch")
		}
	}
}
