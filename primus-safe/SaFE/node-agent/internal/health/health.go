package health

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	internaltimezone "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/timezone"
)

type Registry struct {
	mu         sync.RWMutex
	allowlist  map[string]struct{}
	ready      map[string]bool
	issues     map[string]map[string]struct{}
	degraded   map[string]bool
	results    map[string]map[string]uint64
	counters   map[string]uint64
	gauges     map[string]float64
	lastOK     time.Time
	capability func() any
	sources    []MetricSource
}

type MetricSource interface {
	Name() string
	Gather() ([]byte, error)
}

const maxMetricSourceBytes = 32 * 1024

func (r *Registry) AddMetricSource(source MetricSource) {
	if source == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources = append(r.sources, source)
}

func (r *Registry) SetCapabilityProvider(provider func() any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.capability = provider
}

func New(ids []string) *Registry {
	allowlist := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		allowlist[id] = struct{}{}
	}
	return &Registry{
		allowlist: allowlist,
		ready:     map[string]bool{"configuration": false, "fencing": false, "node_api": false, "state": false},
		issues:    make(map[string]map[string]struct{}),
		degraded:  make(map[string]bool),
		results:   make(map[string]map[string]uint64),
		counters:  make(map[string]uint64),
		gauges:    make(map[string]float64),
	}
}

// SetIssue tracks independent failures beneath one readiness component. It
// avoids last-writer-wins readiness: a successful FSM write for monitor B
// cannot hide a still-failing WAL or monitor A write.
func (r *Registry) SetIssue(component, reason string, active bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if component == "" || reason == "" {
		return
	}
	if active {
		if r.issues[component] == nil {
			r.issues[component] = make(map[string]struct{})
		}
		r.issues[component][reason] = struct{}{}
		return
	}
	delete(r.issues[component], reason)
	if len(r.issues[component]) == 0 {
		delete(r.issues, component)
	}
}

func (r *Registry) SetAllowlist(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.allowlist = make(map[string]struct{}, len(ids))
	for _, id := range ids {
		r.allowlist[id] = struct{}{}
	}
}

func (r *Registry) SetReady(component string, value bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ready[component] = value
	if value && component == "node_api" {
		r.lastOK = internaltimezone.Now()
	}
}

func (r *Registry) SetDegraded(reason string, value bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.degraded[reason] = value
}

func (r *Registry) ObserveResult(id, kind string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, allowed := r.allowlist[id]; !allowed {
		return
	}
	if r.results[id] == nil {
		r.results[id] = make(map[string]uint64)
	}
	r.results[id][kind]++
}

func (r *Registry) Inc(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counters[name]++
}

func (r *Registry) SetGauge(name string, value float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gauges[name] = value
}

func (r *Registry) Ready() (bool, []string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	missing := make([]string, 0)
	for component, value := range r.ready {
		if !value {
			missing = append(missing, component)
		}
	}
	for component, reasons := range r.issues {
		for reason := range reasons {
			missing = append(missing, component+":"+reason)
		}
	}
	sort.Strings(missing)
	return len(missing) == 0, missing
}

func (r *Registry) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/livez", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		ready, missing := r.Ready()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintf(w, "not ready: %s\n", strings.Join(missing, ","))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/metrics", r.serveMetrics)
	mux.HandleFunc("/capabilities", func(w http.ResponseWriter, _ *http.Request) {
		r.mu.RLock()
		provider := r.capability
		r.mu.RUnlock()
		if provider == nil {
			http.Error(w, "capability provider unavailable", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(provider()); err != nil {
			http.Error(w, "encode capability", http.StatusInternalServerError)
		}
	})
	return mux
}

func (r *Registry) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	r.mu.RLock()
	readyValues := make(map[string]bool, len(r.ready))
	for key, value := range r.ready {
		readyValues[key] = value
	}
	issueCount := len(r.issues)
	degradedValues := make(map[string]bool, len(r.degraded))
	for key, value := range r.degraded {
		degradedValues[key] = value
	}
	lastOK := r.lastOK
	results := make(map[string]map[string]uint64, len(r.results))
	for id, values := range r.results {
		results[id] = make(map[string]uint64, len(values))
		for kind, value := range values {
			results[id][kind] = value
		}
	}
	counters := make(map[string]uint64, len(r.counters))
	for key, value := range r.counters {
		counters[key] = value
	}
	gauges := make(map[string]float64, len(r.gauges))
	for key, value := range r.gauges {
		gauges[key] = value
	}
	sources := append([]MetricSource(nil), r.sources...)
	r.mu.RUnlock()

	var output bytes.Buffer
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	ready := 1
	for _, value := range readyValues {
		if !value {
			ready = 0
			break
		}
	}
	if issueCount != 0 {
		ready = 0
	}
	_, _ = fmt.Fprintf(&output, "# TYPE primus_node_agent_ready gauge\nprimus_node_agent_ready %d\n", ready)
	degraded := 0
	for _, value := range degradedValues {
		if value {
			degraded = 1
			break
		}
	}
	_, _ = fmt.Fprintf(&output, "# TYPE primus_node_agent_degraded gauge\nprimus_node_agent_degraded %d\n", degraded)
	if !lastOK.IsZero() {
		_, _ = fmt.Fprintf(&output, "primus_node_agent_last_successful_reconcile_timestamp_seconds %d\n", lastOK.Unix())
	}
	ids := make([]string, 0, len(results))
	for id := range results {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		kinds := make([]string, 0, len(results[id]))
		for kind := range results[id] {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			_, _ = fmt.Fprintf(&output, "primus_node_agent_monitor_results_total{monitor_id=%q,result=%q} %d\n",
				id, kind, results[id][kind])
		}
	}
	for name, value := range counters {
		_, _ = fmt.Fprintf(&output, "primus_node_agent_%s_total %d\n", sanitizeMetric(name), value)
	}
	for name, value := range gauges {
		_, _ = fmt.Fprintf(&output, "primus_node_agent_%s %s\n", sanitizeMetric(name), strconv.FormatFloat(value, 'f', -1, 64))
	}
	for _, source := range sources {
		payload, err := gatherMetricSource(source)
		if err != nil {
			name := sanitizeMetric(source.Name())
			fmt.Fprintf(&output, "# TYPE primus_node_%s_metrics_scrape_success gauge\nprimus_node_%s_metrics_scrape_success 0\n", name, name)
			continue
		}
		output.Write(payload)
	}
	_, _ = w.Write(output.Bytes())
}

func gatherMetricSource(source MetricSource) (payload []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			payload = nil
			err = fmt.Errorf("metric source panic: %v", recovered)
		}
	}()
	payload, err = source.Gather()
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 || len(payload) > maxMetricSourceBytes || bytes.ContainsAny(payload, "\x00\r") {
		return nil, fmt.Errorf("invalid metric source payload")
	}
	for _, line := range bytes.Split(payload, []byte("\n")) {
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if !bytes.HasPrefix(line, []byte("primus_node_")) {
			return nil, fmt.Errorf("metric source emitted an invalid name")
		}
	}
	return payload, nil
}

func sanitizeMetric(value string) string {
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func Serve(ctx context.Context, address string, registry *Registry) error {
	server := &http.Server{Addr: address, Handler: registry.Handler(), ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}
