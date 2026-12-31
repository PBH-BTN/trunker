package conv

import (
	"encoding/hex"
	"unicode/utf8"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// TransUTF8To8859_1 converts UTF-8 encoded Latin-1 text (U+0000..U+00FF) to raw ISO-8859-1 bytes
// without allocating a charmap encoder per call.
func TransUTF8To8859_1(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		b := raw[i]
		if b < utf8.RuneSelf {
			out = append(out, b)
			i++
			continue
		}
		r, size := utf8.DecodeRune(raw[i:])
		if (r == utf8.RuneError && size == 1) || r > 0xFF {
			hlog.Warnf("failed to convert utf8 to 8859-1: invalid or non-latin1 rune,raw:%s", hex.EncodeToString(raw))
			return out
		}
		out = append(out, byte(r))
		i += size
	}
	return out
}

// Trans8859_1ToUTF8 converts raw ISO-8859-1 bytes to UTF-8 without allocating a charmap decoder.
func Trans8859_1ToUTF8(raw []byte) []byte {
	extra := 0
	for _, b := range raw {
		if b >= utf8.RuneSelf {
			extra++
		}
	}
	out := make([]byte, 0, len(raw)+extra)
	for _, b := range raw {
		if b < utf8.RuneSelf {
			out = append(out, b)
		} else {
			out = append(out, 0xC0|(b>>6), 0x80|(b&0x3F))
		}
	}
	return out
}
