package common

import (
	"slices"
	"strconv"
)

// AnnounceResponse encodes a BitTorrent announce response directly from []Peer
// via AppendBencode without intermediate slice or model.Peer allocations.
type AnnounceResponse struct {
	Interval   int64
	Peers      []Peer
	ExternalIP string
	TrackerID  string
	Complete   int
	Incomplete int
	Compact    bool
}

func (r AnnounceResponse) AppendBencode(dst []byte) []byte {
	if r.Compact {
		return AppendAnnounceCompactBencode(dst, r.Complete, r.Incomplete, r.Interval, r.ExternalIP, r.TrackerID, r.Peers)
	}
	return AppendAnnounceBasicBencode(dst, r.Complete, r.Incomplete, r.Interval, r.ExternalIP, r.TrackerID, r.Peers)
}

func appendBencodeString(dst []byte, s string) []byte {
	dst = strconv.AppendInt(dst, int64(len(s)), 10)
	dst = append(dst, ':')
	return append(dst, s...)
}

// AppendAnnounceCompactBencode appends a BEP 3/23/7 compact announce response directly into dst
// from peerList without allocating intermediate peers/peers6 slices or response structs.
func AppendAnnounceCompactBencode(dst []byte, complete, incomplete int, interval int64, externalIP, trackerID string, peerList []Peer) []byte {
	n4, n6 := 0, 0
	for i := range peerList {
		if !peerList[i].HasValidAddr() {
			continue
		}
		if peerList[i].IsIPv6() {
			n6++
		} else {
			n4++
		}
	}
	dst = slices.Grow(dst, 96+len(externalIP)+n4*6+n6*18+len(trackerID))
	dst = append(dst, "d8:completei"...)
	dst = strconv.AppendInt(dst, int64(complete), 10)
	dst = append(dst, "e11:external ip"...)
	dst = appendBencodeString(dst, externalIP)
	dst = append(dst, "10:incompletei"...)
	dst = strconv.AppendInt(dst, int64(incomplete), 10)
	dst = append(dst, "e8:intervali"...)
	dst = strconv.AppendInt(dst, interval, 10)
	dst = append(dst, "e5:peers"...)
	dst = strconv.AppendInt(dst, int64(n4*6), 10)
	dst = append(dst, ':')
	if n4 > 0 {
		for i := range peerList {
			if peerList[i].HasValidAddr() && !peerList[i].IsIPv6() {
				dst = append(dst, peerList[i].Compact[:6]...)
			}
		}
	}
	if n6 > 0 {
		dst = append(dst, "6:peers6"...)
		dst = strconv.AppendInt(dst, int64(n6*18), 10)
		dst = append(dst, ':')
		for i := range peerList {
			if peerList[i].HasValidAddr() && peerList[i].IsIPv6() {
				dst = append(dst, peerList[i].Compact[:18]...)
			}
		}
	}
	if len(trackerID) > 0 {
		dst = append(dst, "10:tracker id"...)
		dst = appendBencodeString(dst, trackerID)
	}
	return append(dst, 'e')
}

// AppendAnnounceBasicBencode appends a BEP 3 non-compact announce response directly into dst
// from peerList without allocating intermediate model.Peer structs, ID strings, or IP strings.
func AppendAnnounceBasicBencode(dst []byte, complete, incomplete int, interval int64, externalIP, trackerID string, peerList []Peer) []byte {
	dst = slices.Grow(dst, 96+len(externalIP)+len(peerList)*80+len(trackerID))
	dst = append(dst, "d8:completei"...)
	dst = strconv.AppendInt(dst, int64(complete), 10)
	dst = append(dst, "e11:external ip"...)
	dst = appendBencodeString(dst, externalIP)
	dst = append(dst, "10:incompletei"...)
	dst = strconv.AppendInt(dst, int64(incomplete), 10)
	dst = append(dst, "e8:intervali"...)
	dst = strconv.AppendInt(dst, interval, 10)
	dst = append(dst, "e5:peersl"...)
	var ipBuf [64]byte
	for i := range peerList {
		p := &peerList[i]
		dst = append(dst, "d2:id20:"...)
		dst = append(dst, p.ID[:]...)
		dst = append(dst, "2:ip"...)
		if addr := p.Addr(); addr.IsValid() {
			ipBytes := addr.AppendTo(ipBuf[:0])
			dst = strconv.AppendInt(dst, int64(len(ipBytes)), 10)
			dst = append(dst, ':')
			dst = append(dst, ipBytes...)
		} else {
			dst = append(dst, "0:"...)
		}
		dst = append(dst, "4:porti"...)
		dst = strconv.AppendInt(dst, int64(p.Port()), 10)
		dst = append(dst, "ee"...)
	}
	dst = append(dst, 'e')
	if len(trackerID) > 0 {
		dst = append(dst, "10:tracker id"...)
		dst = appendBencodeString(dst, trackerID)
	}
	return append(dst, 'e')
}
