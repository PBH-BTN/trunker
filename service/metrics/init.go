package metrics

import (
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/PBH-BTN/trunker/utils/bittorrent"
	"github.com/prometheus/client_golang/prometheus"
)

type metricsState struct {
	counterHandler         map[counterMetrics]*prometheus.CounterVec
	histogramHandler       map[histogramMetrics]*prometheus.HistogramVec
	announceVec            *prometheus.CounterVec
	invalidRequestCounters [invalidReasonCount]prometheus.Counter
	udpRequestCounters     [udpActionCount]prometheus.Counter
	udpErrorCounters       [udpActionCount][udpErrorReasonCount]prometheus.Counter
	udpLatencyObservers    [udpActionCount]prometheus.Observer
	otherAnnounceCounters  [announceSourceCount]prometheus.Counter
	announceCache          [announceSourceCount]atomic.Pointer[map[string]prometheus.Counter]
	knownClientsSnap       atomic.Pointer[map[string]struct{}]
	capReached             atomic.Bool
	announceMu             sync.Mutex
	maxTrackedClients      int
}

var (
	registryMu  sync.Mutex
	registry    *prometheus.Registry
	activeState atomic.Pointer[metricsState]
)

func GetRegistry() *prometheus.Registry {
	registryMu.Lock()
	defer registryMu.Unlock()
	if registry == nil {
		initLocked(DefaultMaxTrackedClients)
	}
	return registry
}

func Init() {
	initWithMaxTrackedClients(DefaultMaxTrackedClients)
}

func initWithMaxTrackedClients(maxClients int) {
	if maxClients <= 0 {
		maxClients = DefaultMaxTrackedClients
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	initLocked(maxClients)
}

func initLocked(maxClients int) {
	reg := prometheus.NewRegistry()
	registry = reg
	if config.AppConfig == nil || !config.AppConfig.Tracker.EnableMetrics {
		activeState.Store(nil)
		return
	}
	counters := registerCounter(reg)
	histograms := registerHistogram(reg)
	registerGauge(reg)

	st := &metricsState{
		counterHandler:    counters,
		histogramHandler:  histograms,
		announceVec:       counters[CounterAnnounce],
		maxTrackedClients: maxClients,
	}

	invalidVec := counters[CounterInvalidRequest]
	for r := InvalidRequestReason(0); r < invalidReasonCount; r++ {
		st.invalidRequestCounters[r] = invalidVec.WithLabelValues(r.String())
	}

	udpReqVec := counters[CounterUDPRequest]
	udpErrVec := counters[CounterUDPRequestError]
	udpLatVec := histograms[HistogramLatency]
	for a := UDPAction(0); a < udpActionCount; a++ {
		actionStr := a.String()
		st.udpRequestCounters[a] = udpReqVec.WithLabelValues(actionStr)
		st.udpLatencyObservers[a] = udpLatVec.WithLabelValues(actionStr)
		for r := UDPErrorReason(0); r < udpErrorReasonCount; r++ {
			st.udpErrorCounters[a][r] = udpErrVec.WithLabelValues(r.String(), actionStr)
		}
	}

	emptyKnown := make(map[string]struct{})
	st.knownClientsSnap.Store(&emptyKnown)
	for s := AnnounceSource(0); s < announceSourceCount; s++ {
		st.otherAnnounceCounters[s] = st.announceVec.WithLabelValues(ClientOther, s.String())
		emptyCache := make(map[string]prometheus.Counter)
		st.announceCache[s].Store(&emptyCache)
	}

	activeState.Store(st)
}

func Enabled() bool {
	return activeState.Load() != nil
}

func RecordInvalidRequest(reason InvalidRequestReason) {
	st := activeState.Load()
	if st == nil || reason < 0 || reason >= invalidReasonCount {
		return
	}
	st.invalidRequestCounters[reason].Inc()
}

func RecordUDPRequest(action UDPAction) {
	st := activeState.Load()
	if st == nil || action < 0 || action >= udpActionCount {
		return
	}
	st.udpRequestCounters[action].Inc()
}

func RecordUDPRequestError(action UDPAction, reason UDPErrorReason) {
	st := activeState.Load()
	if st == nil || action < 0 || action >= udpActionCount || reason < 0 || reason >= udpErrorReasonCount {
		return
	}
	st.udpErrorCounters[action][reason].Inc()
}

func ObserveUDPLatency(action UDPAction, costMicros float64) {
	st := activeState.Load()
	if st == nil || action < 0 || action >= udpActionCount {
		return
	}
	st.udpLatencyObservers[action].Observe(costMicros)
}

func RecordAnnounce(source AnnounceSource, peerID string) {
	st := activeState.Load()
	if st == nil || source < 0 || source >= announceSourceCount {
		return
	}
	st.recordClient(source, bittorrent.ParsePeerID(peerID))
}

func (st *metricsState) recordClient(source AnnounceSource, client string) {
	if !utf8.ValidString(client) {
		client = ClientUnknown
	}
	if m := st.announceCache[source].Load(); m != nil {
		if c, ok := (*m)[client]; ok {
			c.Inc()
			return
		}
	}
	if st.capReached.Load() {
		known := st.knownClientsSnap.Load()
		if known == nil {
			st.otherAnnounceCounters[source].Inc()
			return
		}
		if _, ok := (*known)[client]; !ok {
			st.otherAnnounceCounters[source].Inc()
			return
		}
	}
	st.recordAnnounceSlow(source, client)
}

func (st *metricsState) recordAnnounceSlow(source AnnounceSource, client string) {
	if !utf8.ValidString(client) {
		client = ClientUnknown
	}

	st.announceMu.Lock()
	defer st.announceMu.Unlock()

	cur := *st.announceCache[source].Load()
	if c, ok := cur[client]; ok {
		c.Inc()
		return
	}

	known := *st.knownClientsSnap.Load()
	_, isKnown := known[client]
	if !isKnown && len(known) >= st.maxTrackedClients {
		st.capReached.Store(true)
		st.otherAnnounceCounters[source].Inc()
		return
	}

	client = strings.Clone(client)
	c, err := st.announceVec.GetMetricWithLabelValues(client, source.String())
	if err != nil {
		return
	}

	if !isKnown {
		newKnown := make(map[string]struct{}, len(known)+1)
		for k := range known {
			newKnown[k] = struct{}{}
		}
		newKnown[client] = struct{}{}
		st.knownClientsSnap.Store(&newKnown)
		if len(newKnown) >= st.maxTrackedClients {
			st.capReached.Store(true)
		}
	}

	newCache := make(map[string]prometheus.Counter, len(cur)+1)
	for k, v := range cur {
		newCache[k] = v
	}
	newCache[client] = c
	st.announceCache[source].Store(&newCache)
	c.Inc()
}

func EmitCounter(metrics counterMetrics, value int, labels prometheus.Labels) {
	st := activeState.Load()
	if st == nil {
		return
	}
	if handler, ok := st.counterHandler[metrics]; ok {
		_ = counterAdd(handler, value, labels)
	}
}

func ObserveHistogram(metrics histogramMetrics, cost float64, labels prometheus.Labels) {
	st := activeState.Load()
	if st == nil {
		return
	}
	if handler, ok := st.histogramHandler[metrics]; ok {
		_ = histogramObserve(handler, cost, labels)
	}
}
