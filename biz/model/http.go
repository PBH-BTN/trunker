package model

import (
	"net"
)

type HttpAnnounceRequest struct {
	ClientIP   net.IP
	InfoHash   string `json:"info_hash" query:"info_hash,required"`
	PeerID     string `json:"peer_id" query:"peer_id,required"`
	Event      string `json:"event" query:"event"`
	UserAgent  string
	IP         string   `query:"ip"`
	IPv4       string   `query:"ipv4"`
	IPv6       string   `query:"ipv6"`
	Port       int      `json:"port" query:"port,required"`
	Uploaded   int64    `json:"uploaded" query:"uploaded"`
	Downloaded int64    `json:"downloaded" query:"downloaded"`
	Left       *int64   `json:"left" query:"left"`
	NumWant    int      `default:"50" json:"numwant" query:"numwant"`
	Type       PeerType `json:"type" query:"type"`
	Compact    int8     `default:"1" json:"compact" query:"compact"`
}

// LeftOr returns the reported remaining bytes, or fallback when left was omitted.
func (r *HttpAnnounceRequest) LeftOr(fallback int64) int64 {
	if r == nil || r.Left == nil {
		return fallback
	}
	return *r.Left
}

// Int64Ptr returns a pointer to value for optional numeric request fields.
func Int64Ptr(value int64) *int64 { return &value }

// AnnounceRequest Bittorrent Announce Request https://wiki.theory.org/BitTorrent_Tracker_Protocol
type AnnounceRequest struct {
	HttpAnnounceRequest
	Source Source   `json:"source" query:"source"`
	Offers []*Offer `json:"offers" query:"offers"`
	Conn   *Conn    `form:"-" json:"-" query:"-" header:"-"`
}

type Source int8

const (
	SourceHTTP Source = iota
	SourceUDP
	SourceWS
)

type PeerType int8

const (
	PeerTypeBittorrent PeerType = iota
	PeerTypeWebtorrent
)

type Peer struct {
	ID   string `json:"id" bencode:"id"`
	IP   string `json:"ip" bencode:"ip"`
	Port int    `json:"port" bencode:"port"`
}

type AnnounceBasicResponse struct {
	Interval   int64   `json:"interval" bencode:"interval"`
	Peers      []*Peer `json:"peers" bencode:"peers"`
	ExternalIp string  `json:"externalIp" bencode:"external ip"`
	TrackerId  string  `json:"trackerId" bencode:"tracker id"`
	Complete   int     `json:"complete" bencode:"complete"`
	Incomplete int     `json:"incomplete" bencode:"incomplete"`
}

type AnnounceCompactResponse struct {
	Interval   int64  `json:"interval" bencode:"interval"`
	Peers      []byte `json:"peers" bencode:"peers"`
	Peers6     []byte `json:"peers6" bencode:"peers6,omitempty"`
	ExternalIp string `json:"externalIp" bencode:"external ip"`
	TrackerId  string `json:"trackerId" bencode:"tracker id"`
	Complete   int    `json:"complete" bencode:"complete"`
	Incomplete int    `json:"incomplete" bencode:"incomplete"`
}

type Offer struct {
	OfferID string      `json:"offer_id" query:"offer_id"`
	Offer   OfferDetail `json:"offer" query:"offer"`
}
type OfferDetail struct {
	Type string `json:"type" query:"type"`
	SDP  string `json:"sdp" query:"sdp"`
}
type ErrorResponse struct {
	FailureReason string `json:"failureReason" bencode:"failure reason"`
	Retry         string `json:"retry" bencode:"retry in"`
	TrackerId     string `json:"trackerId" bencode:"tracker id"`
}

type ScrapeRequest struct {
	InfoHashes []string `query:"info_hash"`
}

type ScrapeResponse struct {
	Files map[string]*ScrapeFile `json:"files" bencode:"files"`
}

type ScrapeFile struct {
	Seeder     int `json:"seeder" bencode:"-"`
	Complete   int `json:"complete" bencode:"complete"`
	Incomplete int `json:"incomplete" bencode:"incomplete"`
	Downloaded int `json:"downloaded" bencode:"downloaded"`
}
