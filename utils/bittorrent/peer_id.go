package bittorrent

import (
	"strings"
	"unicode/utf8"
)

func trimNonASCII(s string) string {
	start := 0
	for start < len(s) && s[start] >= 0x80 {
		start++
	}
	end := len(s)
	for end > start && s[end-1] >= 0x80 {
		end--
	}
	return s[start:end]
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// matchCommonClient matches ^-[^-]{6}- and returns the prefix without the trailing '-'.
func matchCommonClient(s string) (string, bool) {
	if len(s) < 8 || s[0] != '-' {
		return "", false
	}
	if s[1] < 0x80 && s[2] < 0x80 && s[3] < 0x80 && s[4] < 0x80 && s[5] < 0x80 && s[6] < 0x80 {
		if s[1] == '-' || s[2] == '-' || s[3] == '-' || s[4] == '-' || s[5] == '-' || s[6] == '-' {
			return "", false
		}
		if s[7] == '-' {
			return s[:7], true
		}
		return "", false
	}
	pos := 1
	for i := 0; i < 6; i++ {
		if pos >= len(s) {
			return "", false
		}
		r, size := utf8.DecodeRuneInString(s[pos:])
		// Reject invalid UTF-8 bytes to match original wasilibs/go-re2 behavior
		// and ensure ParsePeerID never emits invalid UTF-8 Prometheus labels.
		if r == '-' || (r == utf8.RuneError && size == 1) {
			return "", false
		}
		pos += size
	}
	if pos < len(s) && s[pos] == '-' {
		return s[:pos], true
	}
	return "", false
}

// matchBTSpiritClient matches ^-[a-zA-Z]+[0-9]{1,4}.
func matchBTSpiritClient(s string) (string, bool) {
	if len(s) < 3 || s[0] != '-' {
		return "", false
	}
	pos := 1
	for pos < len(s) && isASCIILetter(s[pos]) {
		pos++
	}
	if pos == 1 {
		return "", false
	}
	digits := 0
	for pos < len(s) && digits < 4 && isASCIIDigit(s[pos]) {
		pos++
		digits++
	}
	if digits == 0 {
		return "", false
	}
	return s[:pos], true
}

// matchMGClient matches ^MG-[0-9]+\.[0-9]+\.[0-9]{1,4}.
func matchMGClient(s string) (string, bool) {
	if len(s) < 8 || !strings.HasPrefix(s, "MG-") {
		return "", false
	}
	pos := 3
	dStart := pos
	for pos < len(s) && isASCIIDigit(s[pos]) {
		pos++
	}
	if pos == dStart || pos >= len(s) || s[pos] != '.' {
		return "", false
	}
	pos++
	dStart = pos
	for pos < len(s) && isASCIIDigit(s[pos]) {
		pos++
	}
	if pos == dStart || pos >= len(s) || s[pos] != '.' {
		return "", false
	}
	pos++
	digits := 0
	for pos < len(s) && digits < 4 && isASCIIDigit(s[pos]) {
		pos++
		digits++
	}
	if digits == 0 {
		return "", false
	}
	return s[:pos], true
}

// matchAria2Client matches ^A2-[0-9]+-[0-9]+-[0-9]+- and returns the prefix without the trailing '-'.
func matchAria2Client(s string) (string, bool) {
	if len(s) < 9 || !strings.HasPrefix(s, "A2-") {
		return "", false
	}
	pos := 3
	for part := 0; part < 3; part++ {
		dStart := pos
		for pos < len(s) && isASCIIDigit(s[pos]) {
			pos++
		}
		if pos == dStart || pos >= len(s) || s[pos] != '-' {
			return "", false
		}
		if part == 2 {
			return s[:pos], true
		}
		pos++
	}
	return "", false
}

// matchMiddleDashClient matches ^[a-zA-Z]+[0-9]+- and returns the prefix without the trailing '-'.
func matchMiddleDashClient(s string) (string, bool) {
	if len(s) < 3 {
		return "", false
	}
	pos := 0
	for pos < len(s) && isASCIILetter(s[pos]) {
		pos++
	}
	if pos == 0 {
		return "", false
	}
	dStart := pos
	for pos < len(s) && isASCIIDigit(s[pos]) {
		pos++
	}
	if pos == dStart || pos >= len(s) || s[pos] != '-' {
		return "", false
	}
	return s[:pos], true
}

// ParsePeerID Parse the client name from the peer_id
func ParsePeerID(peerIdRaw string) string {
	peerId := trimNonASCII(peerIdRaw)
	if strings.HasPrefix(peerId, "-XL0019") {
		return "-XL0019" // 这是一个 trick，但是考虑到 2900 的请求中有 2100 都是迅雷贡献的，这个改动非常值得，允许这个方法快速返回而无需进行后续判断。
	}
	if strings.HasPrefix(peerId, "-FD51") { //-FD51]-FdrWCsIvJAk4
		return "-FD51"
	}
	if common, ok := matchCommonClient(peerId); ok {
		return common
	}
	if btSpirit, ok := matchBTSpiritClient(peerId); ok {
		return btSpirit
	}
	if mg, ok := matchMGClient(peerId); ok {
		return mg
	}
	if aria2, ok := matchAria2Client(peerId); ok {
		return aria2
	}
	if middle, ok := matchMiddleDashClient(peerId); ok {
		return middle
	}
	if strings.HasPrefix(peerId, "FD6") { //FD68Ki0o~Jd0mWb(GCY5
		return "FD6"
	}
	if strings.HasPrefix(peerId, "12BS") { //12BS\u007F]A%o\u001FU\u0006
		return "12BS"
	}
	return "unknown"
}
