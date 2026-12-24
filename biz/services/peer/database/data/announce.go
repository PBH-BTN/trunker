package data

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/PBH-BTN/trunker/biz/services/peer/database/entity"
	"github.com/PBH-BTN/trunker/utils/conv"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PeerRepository struct {
	db *gorm.DB
}

func NewPeerRepository(db *gorm.DB) *PeerRepository {
	return &PeerRepository{db: db}
}

// PickPeers randomly picks numWant peers from the database
func (r *PeerRepository) PickPeers(ctx context.Context, currentPeerID string, infoHashRaw string, numWant int, peerType common.PeerType) ([]*entity.Peers, error) {
	var peers []*entity.Peers
	infoHash := hex.EncodeToString(conv.UnsafeStringToBytes(infoHashRaw))
	validTime := time.Now().Add(time.Duration(-1*config.AppConfig.Tracker.TTL) * time.Second)
	err := r.db.WithContext(ctx).Where("info_hash = ? AND peer_id <> ? AND last_seen > ? AND event != ? AND type = ?", infoHash, currentPeerID, validTime, common.PeerEvent_Stopped, peerType).Order("RAND()").Limit(numWant).Find(&peers).Error
	if err != nil {
		return nil, err
	}
	return peers, nil
}

func (r *PeerRepository) SavePeer(ctx context.Context, peer *entity.Peers) error {
	columns := []string{
		`ip`, `ipv4`, `ipv6`, `client_ip`, `port`, `uploaded`,
		`downloaded`, `last_seen`, `user_agent`, `offers`, `updated_at`,
		// A non-stopped refresh without an event must clear a previous Stopped event.
		"`event`",
	}
	if peer.LeftPresent {
		columns = append(columns, "`left`")
	}
	// Persist effective completion separately from the latest event. An omitted
	// left/event preserves the existing value; explicit progress replaces it.
	if peer.Event == int8(common.PeerEvent_Completed) || (peer.LeftPresent && peer.Left == 0) ||
		(peer.LeftPresent && peer.Event != int8(common.PeerEvent_Paused)) {
		columns = append(columns, "`seeder`")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		DoUpdates: clause.AssignmentColumns(columns),
	}).Save(peer).Error
}
