package common

import "testing"

func TestSeederOfferEligibility(t *testing.T) {
	seed := &Peer{Left: 0, Event: PeerEvent_Started}
	leecher := &Peer{Left: 100, Event: PeerEvent_Started}
	completed := &Peer{Left: 100, Event: PeerEvent_Completed}
	partial := &Peer{Left: 100, Event: PeerEvent_Paused}

	if !seed.IsSeeder() {
		t.Fatal("left=0 peer should be a seeder")
	}
	if !completed.IsSeeder() {
		t.Fatal("completed event should identify a seeder")
	}
	if partial.IsSeeder() {
		t.Fatal("paused peer with bytes remaining must remain incomplete")
	}
	pausedZero := &Peer{Left: 0, Event: PeerEvent_Paused}
	if !pausedZero.IsSeeder() {
		t.Fatal("explicit left=0 must identify a seeder even when paused")
	}
	if !CanReceiveOffersFrom(seed, leecher) {
		t.Fatal("seeder offers should reach leechers")
	}
	if !CanReceiveOffersFrom(seed, partial) {
		t.Fatal("seeder offers should reach partial seeds")
	}
	if CanReceiveOffersFrom(seed, completed) {
		t.Fatal("seeder offers must not reach other seeders")
	}
	if !CanReceiveOffersFrom(leecher, seed) {
		t.Fatal("leecher offers should still reach seeders")
	}
	if ParsePeerEvent("paused") != PeerEvent_Paused {
		t.Fatal("paused event was not parsed")
	}
}

func TestPausedAnnouncePreservesExistingSeeder(t *testing.T) {
	seeder := &Peer{Left: 100, Event: PeerEvent_Paused}
	seeder.PreserveSeederStatus(&Peer{Left: 100, Event: PeerEvent_Completed})
	partialSeed := &Peer{Left: 100, Event: PeerEvent_Paused}
	partialSeed.PreserveSeederStatus(&Peer{Left: 100, Event: PeerEvent_Started})

	if !seeder.IsSeeder() {
		t.Fatal("paused announce changed an existing seeder to incomplete")
	}
	stored := &Peer{Left: 100, Event: PeerEvent_Paused}
	stored.SetSeederStatusFrom(seeder)
	if !stored.IsSeeder() {
		t.Fatal("stored paused seeder status was not preserved")
	}
	if partialSeed.IsSeeder() {
		t.Fatal("new paused partial seed must remain incomplete")
	}
	if CanReceiveOffersFrom(seeder, seeder) {
		t.Fatal("seeder offers must not be sent to another seeder")
	}
	if !CanReceiveOffersFrom(seeder, partialSeed) {
		t.Fatal("seeder offers should reach paused partial seeds")
	}
}

 // A missing left field must retain the prior completion classification even
 // when the client does not repeat the completed or paused event.
func TestOmittedLeftPreservesSeederAcrossRefresh(t *testing.T) {
	previous := &Peer{Left: 123, Event: PeerEvent_Completed}
	refresh := &Peer{Left: ^uint64(0), Event: PeerEvent_Unknown}
	refresh.PreserveSeederStatus(previous)
	if refresh.Left != previous.Left || refresh.Event != PeerEvent_Completed || !refresh.IsSeeder() {
		t.Fatalf("omitted left lost the previous seeder state: %+v", refresh)
	}

	partial := &Peer{Left: 456, LeftPresent: true, Event: PeerEvent_Started}
	partial.PreserveSeederStatus(previous)
	if partial.IsSeeder() {
		t.Fatal("explicit positive left must replace the previous seeder state")
	}
	noEventButExplicitLeft := &Peer{Left: 456, LeftPresent: true, Event: PeerEvent_Unknown}
	noEventButExplicitLeft.PreserveSeederStatus(previous)
	if noEventButExplicitLeft.IsSeeder() {
		t.Fatal("explicit positive left with no event must clear the previous completion state")
	}
}

func TestPausedAnnouncePreservesOmittedLeft(t *testing.T) {
	previous := &Peer{Left: 0, LeftPresent: true, Event: PeerEvent_Completed}
	paused := &Peer{Left: ^uint64(0), Event: PeerEvent_Paused}
	paused.PreserveSeederStatus(previous)
	if paused.Left != 0 || !paused.LeftPresent || !paused.IsSeeder() {
		t.Fatalf("paused peer did not preserve completed state: %+v", paused)
	}
}
