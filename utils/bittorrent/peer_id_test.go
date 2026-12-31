package bittorrent

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/PBH-BTN/trunker/utils/conv"
	"github.com/stretchr/testify/assert"
)

func TestParsePeerID(t *testing.T) {
	tests := []struct {
		name     string
		peerID   string
		expected string
	}{
		{
			name:     "validPeerIDWithDashPrefix",
			peerID:   "-qB452B-w(33PK*XDMdD",
			expected: "-qB452B",
		},
		{
			name:     "validPeerIDWithDifferentDashPrefix",
			peerID:   string(conv.TransUTF8To8859_1([]byte("-BC0211-\f\u00a9\u00c4Q\u0000 \u00a7\u000f\u00d1\u00cc\u0084\u0014"))),
			expected: "-BC0211",
		},
		{
			name:     "validPeerIDWithSlashPrefix",
			peerID:   "-SP3604ndasgasgwegaeg",
			expected: "-SP3604",
		},
		{
			name:     "validPeerIDWithSlashPrefixAndNumberSuffic",
			peerID:   "-SP36041dasgasgwegaeg",
			expected: "-SP3604",
		},
		{
			name:     "SP2",
			peerID:   "-SP3605]-adsgasew",
			expected: "-SP3605",
		},
		{
			name:     "UW",
			peerID:   "-UW140Jdgaegeagsgwes",
			expected: "-UW140",
		},
		{
			name:     "Random PeerId",
			peerID:   "qB452B-w(33PK*XDMdD",
			expected: "unknown",
		},
		{
			name:     "peerIDWithLessThanEightCharacters",
			peerID:   "qB452B",
			expected: "unknown",
		},
		{
			name:     "aria21",
			peerID:   "A2-1-35-0-��)\u0014\u0015��\u0006�",
			expected: "A2-1-35-0",
		},
		{
			name:     "aria22",
			peerID:   "A2-1-34-0-��W��f�F",
			expected: "A2-1-34-0",
		},
		{
			name:     "middleDash1",
			peerID:   "TIX0332-77wfm2rcxovo",
			expected: "TIX0332",
		},
		{
			name:     "middleDash2",
			peerID:   "TIX0262-e1f1a6e7g7f3",
			expected: "TIX0262",
		},
		{
			name:     "FD6",
			peerID:   "FD68Ki0o~Jd0mWb(GCY5",
			expected: "FD6",
		},
		{
			name:     "FD5",
			peerID:   "-FD51]�-FdrWCsIvJAk4",
			expected: "-FD51",
		},
		{
			name:     "BS",
			peerID:   "12BS�\u007F]���A%��o\u001F�U\u0006�",
			expected: "12BS",
		},
		{
			name:     "MG",
			peerID:   "MG-3.01.43194l*c0n8.",
			expected: "MG-3.01.4319",
		},
		{
			name:     "qbt",
			peerID:   "-qB5040-aDF2_bJ-PlEs",
			expected: "-qB5040",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParsePeerID(tt.peerID)
			assert.Equal(t, tt.expected, result)
		})
	}
}

var (
	refCommonClients  = regexp.MustCompile(`^-[^-]{6}-`)
	refBTSpiritClients = regexp.MustCompile(`^-[a-zA-Z]+[0-9]{1,4}`)
	refAria2Clients   = regexp.MustCompile(`^A2-[0-9]+-[0-9]+-[0-9]+-`)
	refMGClients      = regexp.MustCompile(`^MG-[0-9]+\.[0-9]+\.[0-9]{1,4}`)
	refMiddleDash     = regexp.MustCompile(`^[a-zA-Z]+[0-9]+-`)
)

// parsePeerIDReference preserves the original 5-regex implementation using Go's stdlib regexp.
func parsePeerIDReference(peerIdRaw string) string {
	peerId := strings.TrimFunc(peerIdRaw, func(r rune) bool {
		return unicode.MaxASCII < r
	})
	if strings.HasPrefix(peerId, "-XL0019") {
		return "-XL0019"
	}
	if strings.HasPrefix(peerId, "-FD51") {
		return "-FD51"
	}
	if common := refCommonClients.FindStringSubmatch(peerId); len(common) > 0 && utf8.ValidString(common[0]) {
		return common[0][:len(common[0])-1]
	}
	if btSpirit := refBTSpiritClients.FindStringSubmatch(peerId); len(btSpirit) > 0 {
		return btSpirit[0]
	}
	if mg := refMGClients.FindStringSubmatch(peerId); len(mg) > 0 {
		return mg[0]
	}
	if aria2 := refAria2Clients.FindStringSubmatch(peerId); len(aria2) > 0 {
		return aria2[0][:len(aria2[0])-1]
	}
	if middle := refMiddleDash.FindStringSubmatch(peerId); len(middle) > 0 {
		return middle[0][:len(middle[0])-1]
	}
	if strings.HasPrefix(peerId, "FD6") {
		return "FD6"
	}
	if strings.HasPrefix(peerId, "12BS") {
		return "12BS"
	}
	return "unknown"
}

func TestParsePeerID_InvalidUTF8(t *testing.T) {
	cases := []struct {
		peerID string
		want   string
	}{
		{"-A\xffB000-123456789012", "unknown"},
		{"-\x80\x81\x82\x83\x84\x85-123456789012", "unknown"},
		{"-qbtShgaer\xffB00000000", "unknown"},
		{"-E1p7Y\xff-j3\xc3pTr\xff", "-E1"},
		{"-FD51]\xff-FdrWCsIvJAk4", "-FD51"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%q", tc.peerID), func(t *testing.T) {
			got := ParsePeerID(tc.peerID)
			assert.True(t, utf8.ValidString(got), "expected valid UTF-8 for %q, got %q", tc.peerID, got)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParsePeerID_EdgeCases(t *testing.T) {
	cases := []string{
		"",
		"-",
		"-a",
		"-a0",
		"-a1234",
		"-a12345",
		"-abcdef-",
		"-abcde-",
		"-abcdefg-",
		"-abc-ef-",
		"-abc\nef-",
		"-abc\x00ef-",
		"-\x80\x81\x82\x83\x84\x85-",
		"\xff\xfe-qB5040-rest\x80\x99",
		"\u4e2d\u6587-qB5040-rest\u00e9",
		"-\u4e2d\u6587abcd-rest",
		"-\u4e2d\u6587abc-rest",
		"-XL0019-whatever",
		"-XL0019",
		"-FD51-whatever",
		"-FD51\xff-x",
		"MG-1.2.3",
		"MG-1.2.34567",
		"MG-1.2.",
		"MG-1..3",
		"MG-a.2.3",
		"MG-.2.3",
		"A2-1-2-3-",
		"A2-1-2-3",
		"A2-12-345-6789-xyz",
		"A2--2-3-",
		"A2-1-2-3a-",
		"TIX0-",
		"TIX-123-",
		"a1-",
		"a-",
		"123-",
		"FD6",
		"FD60-",
		"FD6abc",
		"12BS",
		"12BS\x80\xff",
		"\x80\x81\x82\x83",
		"-AB12-3-",
		"-AB12345-",
		"-AB1234x",
		"-\u00c3\u00a9abcd-",
	}

	for _, s := range cases {
		t.Run(fmt.Sprintf("%q", s), func(t *testing.T) {
			got := ParsePeerID(s)
			assert.True(t, utf8.ValidString(got), "expected valid UTF-8 for %q, got %q", s, got)
			assert.Equal(t, parsePeerIDReference(s), got)
		})
	}
}

func TestParsePeerID_DifferentialAgainstRegexp(t *testing.T) {
	// Combinatorial structured inputs across all rule boundaries.
	prefixes := []string{"", "-", "-XL0019", "-FD51", "MG-", "A2-", "TIX", "FD6", "12BS", "\xff", "\u00e9", "\u4e2d"}
	middles := []string{"", "a", "ab", "AB", "1", "12", "1234", "12345", "1.2.3", "1.2.34567", "1-2-3", "a1b2", "\n", "\x00", "\x80", "\u00ff", "\u4e2d"}
	suffixes := []string{"", "-", "-x", "1", "12345", "abcdef-", "-\xff", "\x80\x81", "\u4e2d"}
	for _, p := range prefixes {
		for _, m := range middles {
			for _, sf := range suffixes {
				s := p + m + sf
				got, want := ParsePeerID(s), parsePeerIDReference(s)
				if !utf8.ValidString(got) {
					t.Fatalf("invalid UTF-8 for %q: got %q", s, got)
				}
				if got != want {
					t.Fatalf("mismatch for %q: got %q, want %q", s, got, want)
				}
			}
		}
	}

	// 10,000 deterministic pseudo-random inputs (ASCII, client-like, and raw binary 0x00..0xFF).
	rng := rand.New(rand.NewPCG(42, 2026))
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~\x00\n\x7f\x80\x9f\xc3\xa9\xff"
	for i := 0; i < 10000; i++ {
		n := rng.IntN(25)
		buf := make([]byte, n)
		mode := i % 3
		for j := 0; j < n; j++ {
			switch mode {
			case 0:
				buf[j] = alphabet[rng.IntN(len(alphabet))]
			case 1:
				buf[j] = byte(rng.IntN(256))
			default:
				if j == 0 && rng.IntN(2) == 0 {
					buf[j] = '-'
				} else {
					buf[j] = "qBTRUXLFMGA2FD12BS0123456789-.\xff"[rng.IntN(31)]
				}
			}
		}
		s := string(buf)
		got, want := ParsePeerID(s), parsePeerIDReference(s)
		if !utf8.ValidString(got) {
			t.Fatalf("random invalid UTF-8 #%d for %q: got %q", i, s, got)
		}
		if got != want {
			t.Fatalf("random mismatch #%d for %q: got %q, want %q", i, s, got, want)
		}
	}
}

func FuzzParsePeerID(f *testing.F) {
	seeds := []string{
		"",
		"-qB5040-aDF2_bJ-PlEs",
		"-XL0019-123456789012",
		"-FD51]\xff-FdrWCsIvJAk4",
		"-SP36041dasgasgwegaeg",
		"-UW140Jdgaegeagsgwes",
		"A2-1-35-0-\x80\x81)\x14\x15",
		"MG-3.01.43194l*c0n8.",
		"TIX0332-77wfm2rcxovo",
		"FD68Ki0o~Jd0mWb(GCY5",
		"12BS\x80\x7f]\xff\xfe",
		"-\u4e2d\u6587abcd-rest",
		"\xff\xfe-abc-ef-\x80",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, want := ParsePeerID(s), parsePeerIDReference(s)
		if !utf8.ValidString(got) {
			t.Fatalf("fuzz invalid UTF-8 for %q: got %q", s, got)
		}
		if got != want {
			t.Fatalf("fuzz mismatch for %q: got %q, want %q", s, got, want)
		}
	})
}

func TestParsePeerID_ZeroAlloc(t *testing.T) {
	inputs := []string{
		"-qB5040-aDF2_bJ-PlEs",
		"-XL0019-123456789012",
		"-SP36041dasgasgwegaeg",
		"A2-1-35-0-0123456789",
		"MG-3.01.43194l*c0n8.",
		"TIX0332-77wfm2rcxovo",
		"FD68Ki0o~Jd0mWb(GCY5",
		"12BS0123456789012345",
		"unknown-random-bytes",
	}
	for _, in := range inputs {
		allocs := testing.AllocsPerRun(1000, func() {
			_ = ParsePeerID(in)
		})
		assert.Equal(t, float64(0), allocs, "expected 0 allocs for %q", in)
	}
}

var benchPeerIDInputs = []string{
	"-qB5040-aDF2_bJ-PlEs",
	"-XL0019-123456789012",
	"-SP36041dasgasgwegaeg",
	"A2-1-35-0-0123456789",
	"MG-3.01.43194l*c0n8.",
	"TIX0332-77wfm2rcxovo",
	"FD68Ki0o~Jd0mWb(GCY5",
	"random-unknown-id-00",
}

func BenchmarkParsePeerID(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ParsePeerID(benchPeerIDInputs[i&7])
	}
}

func BenchmarkParsePeerID_StdRegexp(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = parsePeerIDReference(benchPeerIDInputs[i&7])
	}
}
