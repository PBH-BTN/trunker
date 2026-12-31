package metrics

import (
	"fmt"
	"sync"
	"testing"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetMetricsForTest(t *testing.T, enable bool, maxClients int) {
	t.Helper()
	prevCfg := config.AppConfig
	t.Cleanup(func() {
		config.AppConfig = prevCfg
		registryMu.Lock()
		registry = nil
		activeState.Store(nil)
		registryMu.Unlock()
	})
	if enable {
		cfg := &config.Config{}
		cfg.Tracker.EnableMetrics = true
		config.AppConfig = cfg
		initWithMaxTrackedClients(maxClients)
	} else {
		config.AppConfig = &config.Config{}
		initWithMaxTrackedClients(maxClients)
	}
}

func gatherMap(t *testing.T, reg *prometheus.Registry) map[string]*dto.MetricFamily {
	t.Helper()
	fams, err := reg.Gather()
	require.NoError(t, err)
	out := make(map[string]*dto.MetricFamily, len(fams))
	for _, f := range fams {
		out[f.GetName()] = f
	}
	return out
}

func labelMap(pairs []*dto.LabelPair) map[string]string {
	m := make(map[string]string, len(pairs))
	for _, p := range pairs {
		m[p.GetName()] = p.GetValue()
	}
	return m
}

func findCounterValue(fam *dto.MetricFamily, wantLabels map[string]string) (float64, bool) {
	if fam == nil {
		return 0, false
	}
	for _, metric := range fam.GetMetric() {
		got := labelMap(metric.GetLabel())
		if len(got) != len(wantLabels) {
			continue
		}
		match := true
		for k, v := range wantLabels {
			if got[k] != v {
				match = false
				break
			}
		}
		if match {
			return metric.GetCounter().GetValue(), true
		}
	}
	return 0, false
}

func findHistogramCount(fam *dto.MetricFamily, wantLabels map[string]string) (uint64, float64, bool) {
	if fam == nil {
		return 0, 0, false
	}
	for _, metric := range fam.GetMetric() {
		got := labelMap(metric.GetLabel())
		if len(got) != len(wantLabels) {
			continue
		}
		match := true
		for k, v := range wantLabels {
			if got[k] != v {
				match = false
				break
			}
		}
		if match {
			h := metric.GetHistogram()
			return h.GetSampleCount(), h.GetSampleSum(), true
		}
	}
	return 0, 0, false
}

func TestMetrics_DisabledZeroWork(t *testing.T) {
	resetMetricsForTest(t, false, DefaultMaxTrackedClients)
	assert.False(t, Enabled())

	allocs := testing.AllocsPerRun(1000, func() {
		RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")
		RecordInvalidRequest(InvalidReasonBindError)
		RecordUDPRequest(UDPActionAnnounce)
		RecordUDPRequestError(UDPActionUnknown, UDPErrorInvalidRequest)
		ObserveUDPLatency(UDPActionAnnounce, 123)
	})
	assert.Equal(t, float64(0), allocs)

	// Nil AppConfig must also remain safe.
	config.AppConfig = nil
	Init()
	assert.False(t, Enabled())
	RecordAnnounce(SourceUDP, "-qB5040-aDF2_bJ-PlEs")
	EmitCounter(CounterAnnounce, 1, prometheus.Labels{LabelClient: "x", LabelSource: "http"})
	ObserveHistogram(HistogramLatency, 10, prometheus.Labels{LabelAction: "announce"})
}

func TestMetrics_GetRegistryInitializesOnce(t *testing.T) {
	prevCfg := config.AppConfig
	t.Cleanup(func() {
		config.AppConfig = prevCfg
		registryMu.Lock()
		registry = nil
		activeState.Store(nil)
		registryMu.Unlock()
	})
	cfg := &config.Config{}
	cfg.Tracker.EnableMetrics = true
	config.AppConfig = cfg

	registryMu.Lock()
	registry = nil
	activeState.Store(nil)
	registryMu.Unlock()

	reg1 := GetRegistry()
	require.NotNil(t, reg1)
	assert.True(t, Enabled())
	reg2 := GetRegistry()
	assert.Same(t, reg1, reg2)
}

func TestMetrics_RecordAnnounceAndCap(t *testing.T) {
	resetMetricsForTest(t, true, 5)

	// Verify all four source labels work.
	RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")
	RecordAnnounce(SourceUDP, "-TR4050-012345678901")
	RecordAnnounce(SourceWebsocket, "-DE2110-012345678901")
	RecordAnnounce(SourceWS, "-UT3550-012345678901")
	RecordAnnounce(SourceHTTP, "-LT1200-012345678901")

	// Cap (5) is now reached. A client admitted on SourceHTTP must still get its own series on SourceUDP.
	RecordAnnounce(SourceUDP, "-qB5040-zzzzzzzzzzzz")

	// 20 unknown distinct clients must all collapse into client="other".
	for i := 0; i < 20; i++ {
		pid := fmt.Sprintf("-X%04d-0123456789012", i)
		RecordAnnounce(SourceHTTP, pid)
	}

	fams := gatherMap(t, GetRegistry())
	ann := fams[metricsPrefix+string(CounterAnnounce)]
	require.NotNil(t, ann)

	checks := []struct {
		client string
		source string
		want   float64
	}{
		{"-qB5040", "http", 1},
		{"-qB5040", "udp", 1},
		{"-TR4050", "udp", 1},
		{"-DE2110", "websocket", 1},
		{"-UT3550", "ws", 1},
		{"-LT1200", "http", 1},
		{ClientOther, "http", 20},
	}
	for _, tc := range checks {
		v, ok := findCounterValue(ann, map[string]string{LabelClient: tc.client, LabelSource: tc.source})
		assert.True(t, ok, "missing series client=%s source=%s", tc.client, tc.source)
		assert.Equal(t, tc.want, v, "unexpected count for client=%s source=%s", tc.client, tc.source)
	}

	// Confirm overflow client did not create an individual series.
	_, ok := findCounterValue(ann, map[string]string{LabelClient: "-X0000", LabelSource: "http"})
	assert.False(t, ok)
}

func TestMetrics_TypedCountersAndHistogram(t *testing.T) {
	resetMetricsForTest(t, true, DefaultMaxTrackedClients)

	RecordInvalidRequest(InvalidReasonBindError)
	RecordInvalidRequest(InvalidReasonLengthError)
	RecordInvalidRequest(InvalidReasonLengthError)
	RecordInvalidRequest(InvalidReasonInvalidPort)

	RecordUDPRequest(UDPActionConnect)
	RecordUDPRequest(UDPActionAnnounce)
	RecordUDPRequest(UDPActionScrape)
	RecordUDPRequest(UDPActionUnknown)

	RecordUDPRequestError(UDPActionUnknown, UDPErrorInvalidRequest)
	RecordUDPRequestError(UDPActionConnect, UDPErrorInternal)
	RecordUDPRequestError(UDPActionAnnounce, UDPErrorWriteError)

	ObserveUDPLatency(UDPActionAnnounce, 1500)
	ObserveUDPLatency(UDPActionAnnounce, 2500)

	fams := gatherMap(t, GetRegistry())

	v, ok := findCounterValue(fams[metricsPrefix+string(CounterInvalidRequest)], map[string]string{LabelReason: "bind error"})
	assert.True(t, ok)
	assert.Equal(t, float64(1), v)
	v, ok = findCounterValue(fams[metricsPrefix+string(CounterInvalidRequest)], map[string]string{LabelReason: "info hash or peer id length error"})
	assert.True(t, ok)
	assert.Equal(t, float64(2), v)
	v, ok = findCounterValue(fams[metricsPrefix+string(CounterInvalidRequest)], map[string]string{LabelReason: "invalid port"})
	assert.True(t, ok)
	assert.Equal(t, float64(1), v)

	for action, label := range map[UDPAction]string{
		UDPActionConnect:  "connection",
		UDPActionAnnounce: "announce",
		UDPActionScrape:   "scrape",
		UDPActionUnknown:  "unknown",
	} {
		_ = action
		v, ok = findCounterValue(fams[metricsPrefix+string(CounterUDPRequest)], map[string]string{LabelAction: label})
		assert.True(t, ok, "missing action %s", label)
		assert.Equal(t, float64(1), v)
	}

	v, ok = findCounterValue(fams[metricsPrefix+string(CounterUDPRequestError)], map[string]string{LabelReason: "invalid request", LabelAction: "unknown"})
	assert.True(t, ok)
	assert.Equal(t, float64(1), v)
	v, ok = findCounterValue(fams[metricsPrefix+string(CounterUDPRequestError)], map[string]string{LabelReason: "internal error", LabelAction: "connection"})
	assert.True(t, ok)
	assert.Equal(t, float64(1), v)
	v, ok = findCounterValue(fams[metricsPrefix+string(CounterUDPRequestError)], map[string]string{LabelReason: "write error", LabelAction: "announce"})
	assert.True(t, ok)
	assert.Equal(t, float64(1), v)

	cnt, sum, ok := findHistogramCount(fams[metricsPrefix+string(HistogramLatency)], map[string]string{LabelAction: "announce"})
	assert.True(t, ok)
	assert.Equal(t, uint64(2), cnt)
	assert.Equal(t, float64(4000), sum)
}

func TestMetrics_HotPathZeroAlloc(t *testing.T) {
	resetMetricsForTest(t, true, 2)

	// Warm known clients and trigger cap.
	RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")
	RecordAnnounce(SourceHTTP, "-TR4050-012345678901")
	RecordAnnounce(SourceHTTP, "-ZZ9999-012345678901")

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")
	}), "known client hit should not allocate")

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		RecordAnnounce(SourceHTTP, "-RR1234-012345678901")
	}), "overflow other path should not allocate")

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		RecordInvalidRequest(InvalidReasonBindError)
		RecordUDPRequest(UDPActionAnnounce)
		RecordUDPRequestError(UDPActionUnknown, UDPErrorInvalidRequest)
		ObserveUDPLatency(UDPActionAnnounce, 100)
	}), "fixed-label metrics should not allocate")
}

func TestMetrics_ConcurrentRace(t *testing.T) {
	resetMetricsForTest(t, true, 8)

	known := []string{
		"-qB5040-aDF2_bJ-PlEs",
		"-TR4050-012345678901",
		"-DE2110-012345678901",
		"-XL0019-012345678901",
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if i%2 == 0 {
					RecordAnnounce(AnnounceSource(i%int(announceSourceCount)), known[i%len(known)])
				} else {
					RecordAnnounce(SourceHTTP, fmt.Sprintf("-R%02d%02d-012345678901", gid, i%20))
				}
				RecordInvalidRequest(InvalidRequestReason(i % int(invalidReasonCount)))
				RecordUDPRequest(UDPAction(i % int(udpActionCount)))
				RecordUDPRequestError(UDPAction(i%int(udpActionCount)), UDPErrorReason(i%int(udpErrorReasonCount)))
				ObserveUDPLatency(UDPAction(i%int(udpActionCount)), float64(i*10))
				if i%40 == 0 {
					_, _ = GetRegistry().Gather()
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkRecordAnnounce_Disabled(b *testing.B) {
	prev := config.AppConfig
	b.Cleanup(func() { config.AppConfig = prev })
	config.AppConfig = &config.Config{}
	Init()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")
	}
}

func BenchmarkRecordAnnounce_KnownClient(b *testing.B) {
	prev := config.AppConfig
	b.Cleanup(func() { config.AppConfig = prev })
	cfg := &config.Config{}
	cfg.Tracker.EnableMetrics = true
	config.AppConfig = cfg
	Init()
	RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")
	}
}

func BenchmarkRecordAnnounce_OverflowOther(b *testing.B) {
	prev := config.AppConfig
	b.Cleanup(func() { config.AppConfig = prev })
	cfg := &config.Config{}
	cfg.Tracker.EnableMetrics = true
	config.AppConfig = cfg
	initWithMaxTrackedClients(1)
	RecordAnnounce(SourceHTTP, "-qB5040-aDF2_bJ-PlEs")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		RecordAnnounce(SourceHTTP, "-ZZ9999-aDF2_bJ-PlEs")
	}
}

func TestMetrics_RecordAnnounceInvalidUTF8(t *testing.T) {
	resetMetricsForTest(t, true, 3)

	// Valid-length binary peer IDs containing invalid UTF-8 bytes must never panic.
	invalidPeerIDs := []string{
		"-A\xffB000-123456789012",
		"-\x80\x81\x82\x83\x84\x85-123456789012",
	}
	for _, pid := range invalidPeerIDs {
		RecordAnnounce(SourceHTTP, pid)
		RecordAnnounce(SourceWebsocket, pid)
	}

	// Defense-in-depth: direct invalid UTF-8 client strings passed to recordClient/recordAnnounceSlow
	// must map to "unknown" without panicking or consuming extra tracked-client slots.
	st := activeState.Load()
	require.NotNil(t, st)
	st.recordClient(SourceHTTP, "-A\xffB000")
	st.recordAnnounceSlow(SourceUDP, "-\xfe\xff")

	known := *st.knownClientsSnap.Load()
	assert.Len(t, known, 1, "only \"unknown\" should occupy a tracked-client slot")
	_, hasUnknown := known[ClientUnknown]
	assert.True(t, hasUnknown)

	fams := gatherMap(t, GetRegistry())
	ann := fams[metricsPrefix+string(CounterAnnounce)]
	require.NotNil(t, ann)

	for _, tc := range []struct {
		source string
		want   float64
	}{
		{"http", 3},
		{"websocket", 2},
		{"udp", 1},
	} {
		v, ok := findCounterValue(ann, map[string]string{LabelClient: ClientUnknown, LabelSource: tc.source})
		assert.True(t, ok, "missing unknown series for source=%s", tc.source)
		assert.Equal(t, tc.want, v, "unexpected unknown count for source=%s", tc.source)
	}

	assert.Equal(t, float64(0), testing.AllocsPerRun(1000, func() {
		RecordAnnounce(SourceHTTP, "-A\xffB000-123456789012")
	}), "invalid UTF-8 peer_id should hit cached unknown with 0 allocs")
}
