package metrics

import (
	"context"
	"sync"

	"github.com/PBH-BTN/trunker/biz/services/peer"
	"github.com/PBH-BTN/trunker/biz/services/peer/common"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	GaugeTorrentTotal counterMetrics = "torrents_total"
	GaugeTorrent                     = "shard_torrents"
	GaugePeer         counterMetrics = "shard_peers"
	LabelShards                      = "shards"
)

func gaugeSet(gaugeVec *prometheus.GaugeVec, value uint64, labels prometheus.Labels) error {
	gauge, err := gaugeVec.GetMetricWith(labels)
	if err != nil {
		return err
	}
	gauge.Set(float64(value))
	return nil
}

func registerGauge(registry *prometheus.Registry) map[counterMetrics]prometheus.Collector {
	m := make(map[counterMetrics]prometheus.Collector)
	peerGauge := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: metricsPrefix + string(GaugePeer),
		Help: "Peer counts per shard",
	}, []string{LabelShards})
	torrentGauge := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: metricsPrefix + string(GaugeTorrent),
		Help: "Torrent counts per shard",
	}, []string{LabelShards})
	m[GaugePeer] = peerGauge
	m[GaugeTorrent] = torrentGauge

	var (
		mu         sync.Mutex
		info       *common.StatisticInfo
		fetchCount uint32 // fetch is a very expensive operation, so we only do it every 20 times
	)
	m[GaugeTorrentTotal] = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: metricsPrefix + string(GaugeTorrentTotal),
		Help: "Total Torrent numbers",
	}, func() float64 {
		mu.Lock()
		defer mu.Unlock()
		if info == nil || fetchCount == 20 {
			pm := peer.GetPeerManager()
			if pm == nil {
				return 0
			}
			var err error
			info, err = pm.GetStatistic(context.Background())
			if err != nil || info == nil {
				return 0
			}
			fetchCount = 0
		} else {
			fetchCount++
		}
		for s, v := range info.Shards {
			_ = gaugeSet(peerGauge, v.TotalPeers, prometheus.Labels{LabelShards: s})
			_ = gaugeSet(torrentGauge, v.TotalTorrents, prometheus.Labels{LabelShards: s})
		}
		return float64(info.TotalTorrents)
	})

	for _, h := range m {
		registry.MustRegister(h)
	}

	return m
}
