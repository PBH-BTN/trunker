package conv

import (
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLatin1UTF8RoundTrip(t *testing.T) {
	// Exhaustively test all 256 ISO-8859-1 byte values (0x00..0xFF).
	all := make([]byte, 256)
	for i := 0; i < 256; i++ {
		all[i] = byte(i)
	}

	asUTF8 := Trans8859_1ToUTF8(all)
	assert.True(t, utf8.Valid(asUTF8))
	// 128 ASCII bytes (1 byte each) + 128 non-ASCII bytes (2 bytes each) = 384 bytes.
	require.Len(t, asUTF8, 384)

	back := TransUTF8To8859_1(asUTF8)
	assert.Equal(t, all, back)

	// Pure ASCII fast path.
	ascii := []byte("0123456789abcdefABCD")
	assert.Equal(t, ascii, Trans8859_1ToUTF8(ascii))
	assert.Equal(t, ascii, TransUTF8To8859_1(ascii))

	// Non-Latin1 rune (> U+00FF) stops cleanly and returns prefix without panicking.
	partial := TransUTF8To8859_1([]byte("abc中def"))
	assert.Equal(t, []byte("abc"), partial)
}
