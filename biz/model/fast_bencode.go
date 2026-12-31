package model

import (
	"io"
	"slices"
	"strconv"
	"sync"
)

// this file implements zero-reflection bencode encoding helpers.

const (
	bencodeBufDefaultCap = 1024
	bencodeBufMaxPoolCap = 64 * 1024
)

var bencodeBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, bencodeBufDefaultCap)
		return &b
	},
}

func writePooledBencode(w io.Writer, fn func(dst []byte) []byte) error {
	bp := bencodeBufPool.Get().(*[]byte)
	out := fn((*bp)[:0])
	_, err := w.Write(out)
	if cap(out) <= bencodeBufMaxPoolCap {
		*bp = out[:0]
		bencodeBufPool.Put(bp)
	}
	return err
}

func appendBencodeString(dst []byte, s string) []byte {
	dst = strconv.AppendInt(dst, int64(len(s)), 10)
	dst = append(dst, ':')
	return append(dst, s...)
}

func appendBencodeBytes(dst []byte, b []byte) []byte {
	dst = strconv.AppendInt(dst, int64(len(b)), 10)
	dst = append(dst, ':')
	return append(dst, b...)
}

// AppendBencode appends the bencoded ErrorResponse to dst.
// Example: d14:failure reason11:bad request8:retry in5:never10:tracker id7:defaulte
func (e *ErrorResponse) AppendBencode(dst []byte) []byte {
	dst = slices.Grow(dst, 48+len(e.FailureReason)+len(e.Retry)+len(e.TrackerId))
	dst = append(dst, "d14:failure reason"...)
	dst = appendBencodeString(dst, e.FailureReason)
	dst = append(dst, "8:retry in"...)
	dst = appendBencodeString(dst, e.Retry)
	if len(e.TrackerId) > 0 {
		dst = append(dst, "10:tracker id"...)
		dst = appendBencodeString(dst, e.TrackerId)
	}
	return append(dst, 'e')
}

func (e *ErrorResponse) Bencode(w io.Writer) error {
	return writePooledBencode(w, e.AppendBencode)
}

// AppendBencode appends the bencoded AnnounceCompactResponse to dst.
// Example: d8:completei0e11:external ip4:xxxx10:incompletei2e8:intervali3596e5:peers6:xxxxxx10:tracker id7:Tribbiee
func (a *AnnounceCompactResponse) AppendBencode(dst []byte) []byte {
	dst = slices.Grow(dst, 96+len(a.ExternalIp)+len(a.Peers)+len(a.Peers6)+len(a.TrackerId))
	dst = append(dst, "d8:completei"...)
	dst = strconv.AppendInt(dst, int64(a.Complete), 10)
	dst = append(dst, "e11:external ip"...)
	dst = appendBencodeString(dst, a.ExternalIp)
	dst = append(dst, "10:incompletei"...)
	dst = strconv.AppendInt(dst, int64(a.Incomplete), 10)
	dst = append(dst, "e8:intervali"...)
	dst = strconv.AppendInt(dst, a.Interval, 10)
	dst = append(dst, "e5:peers"...)
	dst = appendBencodeBytes(dst, a.Peers)
	if len(a.Peers6) > 0 {
		dst = append(dst, "6:peers6"...)
		dst = appendBencodeBytes(dst, a.Peers6)
	}
	if len(a.TrackerId) > 0 {
		dst = append(dst, "10:tracker id"...)
		dst = appendBencodeString(dst, a.TrackerId)
	}
	return append(dst, 'e')
}

func (a *AnnounceCompactResponse) Bencode(w io.Writer) error {
	return writePooledBencode(w, a.AppendBencode)
}

// AppendBencode appends the bencoded AnnounceBasicResponse to dst.
func (a *AnnounceBasicResponse) AppendBencode(dst []byte) []byte {
	dst = slices.Grow(dst, 96+len(a.ExternalIp)+len(a.Peers)*80+len(a.TrackerId))
	dst = append(dst, "d8:completei"...)
	dst = strconv.AppendInt(dst, int64(a.Complete), 10)
	dst = append(dst, "e11:external ip"...)
	dst = appendBencodeString(dst, a.ExternalIp)
	dst = append(dst, "10:incompletei"...)
	dst = strconv.AppendInt(dst, int64(a.Incomplete), 10)
	dst = append(dst, "e8:intervali"...)
	dst = strconv.AppendInt(dst, a.Interval, 10)
	dst = append(dst, "e5:peersl"...)
	for _, p := range a.Peers {
		if p == nil {
			continue
		}
		dst = append(dst, "d2:id"...)
		dst = appendBencodeString(dst, p.ID)
		dst = append(dst, "2:ip"...)
		dst = appendBencodeString(dst, p.IP)
		dst = append(dst, "4:porti"...)
		dst = strconv.AppendInt(dst, int64(p.Port), 10)
		dst = append(dst, "ee"...)
	}
	dst = append(dst, 'e')
	if len(a.TrackerId) > 0 {
		dst = append(dst, "10:tracker id"...)
		dst = appendBencodeString(dst, a.TrackerId)
	}
	return append(dst, 'e')
}

func (a *AnnounceBasicResponse) Bencode(w io.Writer) error {
	return writePooledBencode(w, a.AppendBencode)
}
