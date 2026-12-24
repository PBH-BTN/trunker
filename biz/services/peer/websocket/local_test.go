package websocket

import (
	"sync"
	"testing"
	"time"

	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
)

func TestUpdateKnownPeerPreservesCompletedStatusAcrossPausedAnnounce(t *testing.T) {
	stored := &common.Peer{Left: 100, Event: common.PeerEvent_Started}
	completed := &common.Peer{Left: 0, Event: common.PeerEvent_Completed}
	stored, _ = updateKnownPeer(stored, completed)

	paused := &common.Peer{Left: 0, Event: common.PeerEvent_Paused}
	stored, _ = updateKnownPeer(stored, paused)

	if !stored.IsSeeder() {
		t.Fatal("paused announce lost the completion state established by completed announce")
	}
}

func TestFirstStoppedAnnounceDoesNotInsertPeer(t *testing.T) {
	m := newManager()
	req := &model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			InfoHash: "test-info-hash",
			PeerID:   "test-peer",
			Event:    "stopped",
			Type:     model.PeerTypeWebtorrent,
		},
	}

	peers, err := m.HandleAnnouncePeer(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 0 {
		t.Fatalf("returned %d peers for first stopped announce, want 0", len(peers))
	}

	if _, ok := m.infoHashMap.Load(req.InfoHash); ok {
		t.Fatal("first stopped announce must not create a torrent root")
	}
}

func TestUpdateKnownPeerPublishesReplacementSnapshot(t *testing.T) {
	oldConn := &model.Conn{}
	newConn := &model.Conn{}
	known := &common.Peer{ID: "peer", Left: 100, Event: common.PeerEvent_Started, Conn: oldConn}
	announced := &common.Peer{ID: "peer", Left: 0, Event: common.PeerEvent_Completed, Conn: newConn}

	updated, changed := updateKnownPeer(known, announced)
	if !changed {
		t.Fatal("completion transition was not reported")
	}
	if updated.Conn != newConn {
		t.Fatal("replacement connection was not published")
	}
	if known.Conn != oldConn || known.Left != 100 {
		t.Fatal("previous snapshot was mutated")
	}
	if !updated.IsSeeder() {
		t.Fatal("published completed snapshot is not a seeder")
	}
}

func TestOldConnectionCannotRemoveReplacementPeer(t *testing.T) {
	root := &infoHashRoot{peerMap: sync.Map{}}
	oldConn := &model.Conn{}
	newConn := &model.Conn{}
	state := &peerState{}
	state.peer.Store(&common.Peer{ID: "peer", Conn: newConn})
	root.peerMap.Store("peer", state)

	if root.removePeer("peer", oldConn, true) {
		t.Fatal("old connection removed the replacement peer")
	}
	current := state.peer.Load()
	if current == nil || current.Conn != newConn {
		t.Fatal("replacement peer was not retained")
	}
	if !root.removePeer("peer", newConn, true) {
		t.Fatal("active connection failed to remove its peer")
	}
	if _, ok := root.peerMap.Load("peer"); ok {
		t.Fatal("peer state remained after active connection closed")
	}
}

func TestStaleAnnounceCannotOverwriteNewerSnapshot(t *testing.T) {
	current := &common.Peer{ID: "peer", Left: 0, Event: common.PeerEvent_Completed, Sequence: 2}
	stale := &common.Peer{ID: "peer", Left: 100, Event: common.PeerEvent_Paused, Sequence: 1}

	updated, changed := updateKnownPeer(current, stale)
	if changed || updated != current {
		t.Fatal("stale announce replaced a newer peer snapshot")
	}
	if !updated.IsSeeder() {
		t.Fatal("stale paused announce lost the completed state")
	}
}

func TestStoppedPeerTombstoneBlocksOlderInFlightAnnounce(t *testing.T) {
	root := &infoHashRoot{}
	state, olderTurn, waitOlder, finishOlder, releaseOlder := root.acquirePeerState("peer", true, true)
	waitOlder()
	state.peer.Store(&common.Peer{ID: "peer", Event: common.PeerEvent_Started, Sequence: olderTurn.sequence})

	stopped := make(chan bool, 1)
	go func() { stopped <- root.removePeer("peer", nil, false) }()
	deadline := time.Now().Add(time.Second)
	for state.tail.Load() == olderTurn && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if state.tail.Load() == olderTurn {
		t.Fatal("stop did not reserve a sequence while the earlier announce was in flight")
	}
	select {
	case <-stopped:
		t.Fatal("stop overtook the earlier in-flight announce")
	default:
	}

	finishOlder()
	select {
	case ok := <-stopped:
		if !ok {
			t.Fatal("stop failed to retire the peer after the earlier announce committed")
		}
	case <-time.After(time.Second):
		t.Fatal("stop did not proceed after the earlier announce committed")
	}
	if state.peer.Load() != retiredPeer {
		t.Fatal("stop did not publish a tombstone")
	}
	releaseOlder()
	if _, ok := root.peerMap.Load("peer"); ok {
		t.Fatal("tombstone was not reclaimed after in-flight announce released it")
	}
}


// TestPeerAnnouncementsCommitInReservationOrder protects state transitions
// when a later paused announce reaches the update path before an earlier
// completed announce has finished publishing.
func TestPeerAnnouncementsCommitInReservationOrder(t *testing.T) {
	root := &infoHashRoot{}
	state, completedTurn, waitCompleted, finishCompleted, releaseCompleted := root.acquirePeerState("peer", true, true)
	defer releaseCompleted()
	state2, pausedTurn, waitPaused, finishPaused, releasePaused := root.acquirePeerState("peer", true, true)
	defer releasePaused()
	if state != state2 {
		t.Fatal("announces did not reserve an increasing sequence on the same peer state")
	}

	pausedDone := make(chan struct{})
	go func() {
		waitPaused()
		if pausedTurn.sequence <= completedTurn.sequence {
			t.Errorf("paused sequence %d did not follow completed sequence %d", pausedTurn.sequence, completedTurn.sequence)
		}
		current := state2.peer.Load()
		updated, _ := updateKnownPeer(current, &common.Peer{
			ID: "peer", Left: 100, Event: common.PeerEvent_Paused, Sequence: pausedTurn.sequence,
		})
		state2.peer.Store(updated)
		finishPaused()
		close(pausedDone)
	}()

	waitCompleted()
	state.peer.Store(&common.Peer{
		ID: "peer", Left: 0, LeftPresent: true, Event: common.PeerEvent_Completed, Sequence: completedTurn.sequence,
	})
	finishCompleted()

	select {
	case <-pausedDone:
	case <-time.After(time.Second):
		t.Fatal("paused announce did not proceed after the earlier announce committed")
	}
	if current := state.peer.Load(); current == nil || !current.IsSeeder() {
		t.Fatal("paused announce overwrote the completion state from the earlier announce")
	}
}

func TestNewAnnounceCanReviveStoppedPeer(t *testing.T) {
	root := &infoHashRoot{}
	state, _, waitOlder, finishOlder, releaseOlder := root.acquirePeerState("peer", true, true)
	waitOlder()
	state.peer.Store(&common.Peer{ID: "peer", Event: common.PeerEvent_Started})
	finishOlder()
	if !root.removePeer("peer", nil, false) {
		t.Fatal("stop failed")
	}
	stateNew, newTurn, waitNew, finishNew, releaseNew := root.acquirePeerState("peer", true, true)
	defer releaseNew()
	waitNew()
	defer finishNew()
	if stateNew != state {
		t.Fatal("new announce did not reuse the pinned tombstone")
	}
	peer := &common.Peer{ID: "peer", Event: common.PeerEvent_Started, Sequence: newTurn.sequence}
	if !stateNew.peer.CompareAndSwap(retiredPeer, peer) {
		t.Fatal("new announce could not revive stopped peer")
	}
	releaseOlder()
}
