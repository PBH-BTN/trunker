package common

import (
	"sync/atomic"

	"github.com/PBH-BTN/trunker/biz/model"
)

// ScrapeCounter maintains incremental scrape counts for a single swarm.
type ScrapeCounter struct {
	complete   atomic.Int64
	incomplete atomic.Int64
	downloaded atomic.Int64
	seeder     atomic.Int64
}

func peerScrapeContrib(left uint64, event PeerEvent) (complete, incomplete, downloaded, seeder int64) {
	if left == 0 {
		downloaded = 1
		complete = 1
		if event != PeerEvent_Stopped {
			seeder = 1
		}
		return
	}
	if event == PeerEvent_Completed {
		complete = 1
	} else {
		incomplete = 1
	}
	return
}

func (s *ScrapeCounter) Add(left uint64, event PeerEvent) {
	c, inc, dl, sd := peerScrapeContrib(left, event)
	if c != 0 {
		s.complete.Add(c)
	}
	if inc != 0 {
		s.incomplete.Add(inc)
	}
	if dl != 0 {
		s.downloaded.Add(dl)
	}
	if sd != 0 {
		s.seeder.Add(sd)
	}
}

func (s *ScrapeCounter) Remove(left uint64, event PeerEvent) {
	c, inc, dl, sd := peerScrapeContrib(left, event)
	if c != 0 {
		s.complete.Add(-c)
	}
	if inc != 0 {
		s.incomplete.Add(-inc)
	}
	if dl != 0 {
		s.downloaded.Add(-dl)
	}
	if sd != 0 {
		s.seeder.Add(-sd)
	}
}

func (s *ScrapeCounter) Update(oldLeft uint64, oldEvent PeerEvent, newLeft uint64, newEvent PeerEvent) {
	oc, oinc, odl, osd := peerScrapeContrib(oldLeft, oldEvent)
	nc, ninc, ndl, nsd := peerScrapeContrib(newLeft, newEvent)
	if d := nc - oc; d != 0 {
		s.complete.Add(d)
	}
	if d := ninc - oinc; d != 0 {
		s.incomplete.Add(d)
	}
	if d := ndl - odl; d != 0 {
		s.downloaded.Add(d)
	}
	if d := nsd - osd; d != 0 {
		s.seeder.Add(d)
	}
}

func (s *ScrapeCounter) Snapshot() *model.ScrapeFile {
	return &model.ScrapeFile{
		Complete:   int(max(0, s.complete.Load())),
		Incomplete: int(max(0, s.incomplete.Load())),
		Downloaded: int(max(0, s.downloaded.Load())),
		Seeder:     int(max(0, s.seeder.Load())),
	}
}
