package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/biz/model"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	peer "github.com/PBH-BTN/trunker/biz/services/peer/websocket"
	"github.com/PBH-BTN/trunker/service/metrics"
	"github.com/PBH-BTN/trunker/utils/conv"
	"github.com/PBH-BTN/trunker/utils/http"
	"github.com/PBH-BTN/trunker/utils/webtorrent"
	"github.com/bytedance/gopkg/lang/fastrand"
	"github.com/bytedance/sonic"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	hertz "github.com/cloudwego/hertz/pkg/common/utils"
	"github.com/hertz-contrib/websocket"
	"github.com/lestrrat-go/choose"
)

var u = websocket.HertzUpgrader{
	CheckOrigin: func(ctx *app.RequestContext) bool {
		return true // don't check origin for client
	},
} // use default options

// wsMessage decodes any WebTorrent tracker frame in a single sonic.Unmarshal pass,
// avoiding repeated sonic.Get scans and stdlib encoding/json fallback.
type wsMessage struct {
	Action     string          `json:"action"`
	Answer     json.RawMessage `json:"answer"`
	InfoHash   json.RawMessage `json:"info_hash"`
	PeerID     string          `json:"peer_id"`
	ToPeerID   string          `json:"to_peer_id"`
	Event      string          `json:"event"`
	Port       int             `json:"port"`
	Uploaded   int64           `json:"uploaded"`
	Downloaded int64           `json:"downloaded"`
	Left       int64           `json:"left"`
	NumWant    int             `json:"numwant"`
	Type       model.PeerType  `json:"type"`
	Compact    int8            `json:"compact"`
	Source     model.Source    `json:"source"`
	Offers     []*model.Offer  `json:"offers"`
}

func (m *wsMessage) hasAnswer() bool {
	trimmed := bytes.TrimSpace(m.Answer)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func parseWSMessage(raw []byte) (wsMessage, error) {
	var msg wsMessage
	if err := sonic.Unmarshal(raw, &msg); err != nil {
		return wsMessage{}, err
	}
	return msg, nil
}

func decodeWSInfoHashString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", errors.New("invalid info_hash")
	}
	var s string
	if err := sonic.Unmarshal(trimmed, &s); err != nil {
		return "", err
	}
	return s, nil
}

func decodeWSScrapeInfoHashes(raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("info_hash can't be empty")
	}
	switch trimmed[0] {
	case '[':
		var list []string
		if err := sonic.Unmarshal(trimmed, &list); err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, errors.New("info_hash can't be empty")
		}
		return list, nil
	case '"':
		var single string
		if err := sonic.Unmarshal(trimmed, &single); err != nil {
			return nil, err
		}
		return []string{single}, nil
	default:
		return nil, errors.New("info_hash can't be empty")
	}
}

func HandleWebTorrent(ctx context.Context, c *app.RequestContext) {
	err := u.Upgrade(c, func(conn *websocket.Conn) {
		wrapConn := model.NewConn(conn)
		defer wrapConn.Close()
		for {
			_, message, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNoStatusReceived, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
					_ = wrapConn.Close()
					break
				}
				hlog.CtxErrorf(ctx, "failed to read from websocket:%s", err.Error())
				break
			}
			wsMsg, err := parseWSMessage(message)
			if err != nil || wsMsg.Action == "" {
				if err != nil {
					hlog.CtxErrorf(ctx, "get action error: %s", err.Error())
				} else {
					hlog.CtxErrorf(ctx, "get action error: empty action")
				}
				metrics.RecordInvalidRequest(metrics.InvalidReasonBindError)
				_ = webtorrent.ResponseErr(wrapConn, errors.New("get action error"))
				_ = wrapConn.Close()
				return
			}
			switch wsMsg.Action {
			case "announce":
				if wsMsg.hasAnswer() {
					if err = handleWSAnswer(ctx, &wsMsg, message); err != nil {
						hlog.CtxErrorf(ctx, "handle answer error: %s", err.Error())
						err = nil
					}
					break
				}
				err = handleWSAnnounce(ctx, &wsMsg, c, wrapConn)
			case "scrape":
				err = handleWSScrape(ctx, &wsMsg, wrapConn)
			default:
				_ = webtorrent.ResponseErr(wrapConn, errors.New("invalid action"))
				_ = wrapConn.Close()
				return
			}
			if err != nil {
				hlog.CtxErrorf(ctx, "handle action error: %s", err.Error())
				_ = webtorrent.ResponseErr(wrapConn, err)
				_ = wrapConn.Close()
				return
			}
		}
	})
	if err != nil {
		hlog.CtxInfof(ctx, "websocket upgrade error: %s", err.Error())
		http.ResponseErrCustom(c, 406, errors.New("only support websocket protocol"))
		return
	}
}

func handleWSAnswer(ctx context.Context, wsMsg *wsMessage, rawMsg []byte) error {
	infoHash, err := decodeWSInfoHashString(wsMsg.InfoHash)
	if err != nil {
		return err
	}
	infoHash = conv.UnsafeBytesToString(conv.TransUTF8To8859_1(conv.UnsafeStringToBytes(infoHash)))
	peerId := conv.UnsafeBytesToString(conv.TransUTF8To8859_1(conv.UnsafeStringToBytes(wsMsg.ToPeerID)))
	if len(peerId) == 0 {
		return errors.New("invalid peerId")
	}
	return peer.GetWSManager().AnswerToPeer(ctx, infoHash, peerId, rawMsg)
}

func handleWSAnnounce(ctx context.Context, wsMsg *wsMessage, c *app.RequestContext, conn *model.Conn) error {
	infoHash, err := decodeWSInfoHashString(wsMsg.InfoHash)
	if err != nil {
		metrics.RecordInvalidRequest(metrics.InvalidReasonBindError)
		return err
	}
	req := model.AnnounceRequest{
		HttpAnnounceRequest: model.HttpAnnounceRequest{
			// The raw info hash and peer_id are utf-8 encoded bytes, which should be converted to iso-8859-1.
			InfoHash:   conv.UnsafeBytesToString(conv.TransUTF8To8859_1(conv.UnsafeStringToBytes(infoHash))),
			PeerID:     conv.UnsafeBytesToString(conv.TransUTF8To8859_1(conv.UnsafeStringToBytes(wsMsg.PeerID))),
			Event:      wsMsg.Event,
			Port:       wsMsg.Port,
			Uploaded:   wsMsg.Uploaded,
			Downloaded: wsMsg.Downloaded,
			Left:       wsMsg.Left,
			NumWant:    wsMsg.NumWant,
			Type:       model.PeerTypeWebtorrent,
			Compact:    wsMsg.Compact,
		},
		Source:    model.SourceWS,
		Offers:    wsMsg.Offers,
		Conn:      conn,
		PeerEvent: model.ParsePeerEvent(wsMsg.Event),
	}
	if !validAnnounceReq(&req.HttpAnnounceRequest) {
		return errors.New("invalid request")
	}
	metrics.RecordAnnounce(metrics.SourceWebsocket, req.PeerID)
	req.ClientIP = http.GetClientIP(ctx, c)
	if !common.DisableSaveUA() {
		req.UserAgent = common.TruncateUABytes(c.UserAgent())
	}
	if req.NumWant == 0 || req.NumWant > 500 {
		req.NumWant = 50
	}
	res, err := peer.GetWSManager().HandleAnnouncePeer(ctx, &req)
	if err != nil {
		return err
	}
	scrape, err := peer.GetWSManager().Scrape(ctx, req.InfoHash)
	if err != nil {
		return err
	}
	resp := hertz.H{
		"action":     "announce",
		"interval":   config.AppConfig.Tracker.TTL + int64(fastrand.Intn(201)-100),
		"incomplete": scrape.Incomplete,
		"complete":   scrape.Complete,
		"info_hash":  conv.UnsafeBytesToString(conv.Trans8859_1ToUTF8(conv.UnsafeStringToBytes(req.InfoHash))),
	}
	if err := conn.WriteJSON(resp); err != nil {
		hlog.CtxErrorf(ctx, "write response error: %s", err.Error())
		return err
	}
	if len(req.Offers) > 0 {
		if len(req.Offers) == len(res) {
			for i, to := range res {
				if to.ID != req.PeerID && i < len(req.Offers) {
					if err := sendOffer(ctx, to, req.Offers[i], req.InfoHash, req.PeerID); err != nil {
						hlog.CtxErrorf(ctx, "failed to send offer: %s", err.Error())
					}
				}
			}
		} else {
			picker := choose.Slice(req.Offers)
			for _, p := range res {
				if p.ID != req.PeerID {
					if err := sendOffer(ctx, p, picker.One(), req.InfoHash, req.PeerID); err != nil {
						hlog.CtxErrorf(ctx, "failed to send offer: %s", err.Error())
					}
				}
			}
		}
	}
	return nil
}

func handleWSScrape(ctx context.Context, wsMsg *wsMessage, conn *model.Conn) error {
	infoHashes, err := decodeWSScrapeInfoHashes(wsMsg.InfoHash)
	if err != nil {
		return err
	}
	ret := make(map[string]*model.ScrapeFile, len(infoHashes))
	manager := peer.GetWSManager()
	for _, infoHash := range infoHashes {
		var err error
		ret[infoHash], err = manager.Scrape(ctx, string(conv.TransUTF8To8859_1(conv.UnsafeStringToBytes(infoHash))))
		if err != nil {
			return err
		}
	}
	resp := hertz.H{
		"action": "scrape",
		"files":  ret,
	}
	if err := conn.WriteJSON(resp); err != nil {
		hlog.CtxErrorf(ctx, "write response error: %s", err.Error())
		return err
	}
	return nil
}

func sendOffer(_ context.Context, target *peer.Peer, o *model.Offer, infoHash string, peerId string) error {
	offer := hertz.H{
		"action":    "announce",
		"info_hash": conv.UnsafeBytesToString(conv.Trans8859_1ToUTF8(conv.UnsafeStringToBytes(infoHash))),
		"offer_id":  o.OfferID,
		"peer_id":   peerId,
		"offer":     o.Offer,
	}
	if conn := target.GetConn(); conn != nil { // this may be nil while closing the connection
		if err := conn.WriteJSON(offer); err != nil {
			return err
		}
	}
	return nil
}
