package database

import (
	"encoding/hex"
	"math"
	"testing"

	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/biz/services/peer/database/entity"
)

func TestDatabaseAdaptorPreservesLeftPresence(t *testing.T) {
	omitted := CommonToDB("hash", &common.Peer{ID: "peer", Left: math.MaxUint64})
	if omitted.LeftPresent {
		t.Fatal("omitted left was marked as explicitly present")
	}

	explicit := CommonToDB("hash", &common.Peer{ID: "peer", Left: 0, LeftPresent: true})
	if !explicit.LeftPresent || explicit.Left != 0 {
		t.Fatal("explicit left=0 was not preserved")
	}

	loaded := DBToCommon(&entity.Peers{
		PeerID: hex.EncodeToString([]byte("peer")),
		Left:   0,
	})
	if !loaded.LeftPresent || loaded.Left != 0 {
		t.Fatal("database-loaded left value was not marked present")
	}

	completed := CommonToDB("hash", &common.Peer{
		ID: "completed", Left: 100, Event: common.PeerEvent_Completed,
	})
	if !completed.Seeder {
		t.Fatal("completed event without left did not persist effective seeder state")
	}

	paused := DBToCommon(&entity.Peers{
		PeerID: hex.EncodeToString([]byte("paused")),
		Left:   100,
		Seeder: true,
		Event:  int8(common.PeerEvent_Paused),
	})
	if !paused.IsSeeder() {
		t.Fatal("persisted seeder state was not restored from the database")
	}
}
