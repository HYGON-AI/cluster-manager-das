// Copyright (C) 2026 Hygon Information Technology Co., Ltd.
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

//go:embed schema.sql
var schema string

const apiPath = "/lens/v1/gpu-aggregation/namespaces/hourly-stats"
const resource = "hygon.com/hcu"
const workspaceLabel = "primus-safe.workspace.id"
const workloadLabel = "primus-safe.workload.id"

var validName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

type Server struct {
	db                                          *sql.DB
	client, kubeClient                          *http.Client
	safeURL, vmURL, kubeURL, tokenFile, cluster string
	mu                                          sync.RWMutex
	lastGood                                    time.Time
}
type Metadata struct {
	Name, Namespace, UID string
	Labels               map[string]string
}
type Container struct {
	RestartPolicy string
	Resources     struct{ Requests, Limits map[string]string }
}
type Pod struct {
	Metadata Metadata
	Spec     struct {
		NodeName                   string
		Containers, InitContainers []Container
		Overhead                   map[string]string
	}
	Status struct{ Phase string }
}
type Node struct {
	Metadata Metadata
	Status   struct{ Allocatable map[string]string }
}
type Workspace struct {
	Metadata Metadata
	Spec     struct{ Cluster string }
}
type Snapshot struct {
	Namespace           string
	Allocated, Capacity float64
	Workloads           int
}
type Hour struct {
	Cluster           string   `json:"cluster_name"`
	Namespace         string   `json:"namespace"`
	Time              string   `json:"stat_hour"`
	Utilization       *float64 `json:"avg_utilization"`
	Allocation        *float64 `json:"allocation_rate"`
	Allocated         *float64 `json:"allocated_gpu_count"`
	Capacity          *float64 `json:"total_gpu_capacity"`
	Workloads         *int64   `json:"active_workload_count"`
	UtilSamples       int64    `json:"utilization_samples"`
	AllocationSamples int      `json:"allocation_samples"`
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func quantity(m map[string]string) (float64, error) {
	v := m[resource]
	if v == "" {
		return 0, nil
	}
	n, e := strconv.ParseFloat(v, 64)
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n != math.Trunc(n) {
		return 0, fmt.Errorf("invalid HCU quantity")
	}
	return n, nil
}
func containerRequest(c Container) (float64, error) {
	if _, ok := c.Resources.Requests[resource]; ok {
		return quantity(c.Resources.Requests)
	}
	return quantity(c.Resources.Limits)
}

// Kubernetes effective requests: app sum plus restartable init sidecars, or the
// largest init phase including sidecars already started, plus pod overhead.
func podRequest(p Pod) (float64, error) {
	var apps, sidecars, peak float64
	for _, c := range p.Spec.Containers {
		n, e := containerRequest(c)
		if e != nil {
			return 0, e
		}
		apps += n
	}
	for _, c := range p.Spec.InitContainers {
		n, e := containerRequest(c)
		if e != nil {
			return 0, e
		}
		if c.RestartPolicy == "Always" {
			sidecars += n
			peak = math.Max(peak, sidecars)
		} else {
			peak = math.Max(peak, sidecars+n)
		}
	}
	overhead, e := quantity(p.Spec.Overhead)
	return math.Max(apps+sidecars, peak) + overhead, e
}
func snapshots(workspaces []Workspace, nodes []Node, pods []Pod, cluster string) ([]Snapshot, error) {
	stats := map[string]*Snapshot{}
	tasks := map[string]map[string]bool{}
	for _, w := range workspaces {
		if w.Spec.Cluster == cluster {
			stats[w.Metadata.Name] = &Snapshot{Namespace: w.Metadata.Name}
			tasks[w.Metadata.Name] = map[string]bool{}
		}
	}
	for _, n := range nodes {
		if s := stats[n.Metadata.Labels[workspaceLabel]]; s != nil {
			v, e := quantity(n.Status.Allocatable)
			if e != nil {
				return nil, e
			}
			s.Capacity += v
		}
	}
	for _, p := range pods {
		s := stats[p.Metadata.Namespace]
		if s == nil || p.Spec.NodeName == "" || (p.Status.Phase != "Running" && p.Status.Phase != "Pending") {
			continue
		}
		n, e := podRequest(p)
		if e != nil {
			return nil, e
		}
		s.Allocated += n
		if n > 0 {
			id := p.Metadata.Labels[workloadLabel]
			if id == "" {
				id = "pod:" + p.Metadata.UID
			}
			tasks[s.Namespace][id] = true
		}
	}
	out := []Snapshot{}
	for ns, s := range stats {
		s.Workloads = len(tasks[ns])
		out = append(out, *s)
	}
	return out, nil
}

func readJSON(ctx context.Context, client *http.Client, uri string, headers http.Header, out any) (int, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if e != nil {
		return 0, e
	}
	req.Header = headers
	resp, e := client.Do(req)
	if e != nil {
		return 0, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return resp.StatusCode, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	e = json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
	return resp.StatusCode, e
}
func (s *Server) kube(ctx context.Context, path string, out any) error {
	token, e := os.ReadFile(s.tokenFile)
	if e != nil {
		return e
	}
	_, e = readJSON(ctx, s.kubeClient, s.kubeURL+path, http.Header{"Authorization": {"Bearer " + strings.TrimSpace(string(token))}}, out)
	return e
}
func (s *Server) collectAllocation(ctx context.Context, now time.Time) ([]Snapshot, error) {
	var ws struct{ Items []Workspace }
	var nodes struct{ Items []Node }
	var pods struct{ Items []Pod }
	if e := s.kube(ctx, "/apis/hygon.com/v1/workspaces", &ws); e != nil {
		return nil, e
	}
	if e := s.kube(ctx, "/api/v1/nodes", &nodes); e != nil {
		return nil, e
	}
	if e := s.kube(ctx, "/api/v1/pods", &pods); e != nil {
		return nil, e
	}
	list, e := snapshots(ws.Items, nodes.Items, pods.Items, s.cluster)
	if e != nil {
		return nil, e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	for _, v := range list {
		_, e = tx.ExecContext(ctx, `INSERT INTO allocation_samples VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(cluster_name,namespace,sample_time) DO UPDATE SET allocated=excluded.allocated,capacity=excluded.capacity,workloads=excluded.workloads`, s.cluster, v.Namespace, now.Unix()/60*60, v.Allocated, v.Capacity, v.Workloads)
		if e != nil {
			return nil, e
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO hourly_stats(cluster_name,namespace,hour,allocation_rate,allocated_gpu_count,total_gpu_capacity,active_workload_count,allocation_samples)
   SELECT cluster_name,namespace,$3,avg(allocated/nullif(capacity,0)),avg(allocated),avg(capacity),(array_agg(workloads ORDER BY sample_time DESC))[1],count(*) FROM allocation_samples WHERE cluster_name=$1 AND namespace=$2 AND sample_time >= $3 AND sample_time < $3+3600 GROUP BY cluster_name,namespace
   ON CONFLICT(cluster_name,namespace,hour) DO UPDATE SET allocation_rate=excluded.allocation_rate,allocated_gpu_count=excluded.allocated_gpu_count,total_gpu_capacity=excluded.total_gpu_capacity,active_workload_count=excluded.active_workload_count,allocation_samples=excluded.allocation_samples,updated_at=now()`, s.cluster, v.Namespace, now.Unix()/3600*3600)
		if e != nil {
			return nil, e
		}
	}
	return list, tx.Commit()
}

type PromResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Values [][]json.RawMessage `json:"values"`
			Value  []json.RawMessage   `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func sample(pair []json.RawMessage) (int64, float64, error) {
	if len(pair) != 2 {
		return 0, 0, errors.New("invalid metric sample")
	}
	var stamp float64
	var raw string
	if e := json.Unmarshal(pair[0], &stamp); e != nil {
		return 0, 0, e
	}
	if e := json.Unmarshal(pair[1], &raw); e != nil {
		return 0, 0, e
	}
	v, e := strconv.ParseFloat(raw, 64)
	if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, 0, errors.New("non-finite metric")
	}
	return int64(stamp), v, nil
}
func (s *Server) prom(ctx context.Context, q string, start, end int64, step int64) (map[int64]float64, error) {
	p := url.Values{"query": {q}, "time": {strconv.FormatInt(end, 10)}}
	path := "/api/v1/query"
	if step > 0 {
		path = "/api/v1/query_range"
		p.Set("start", strconv.FormatInt(start, 10))
		p.Set("end", strconv.FormatInt(end, 10))
		p.Set("step", strconv.FormatInt(step, 10))
	}
	var response PromResponse
	_, e := readJSON(ctx, s.client, s.vmURL+path+"?"+p.Encode(), nil, &response)
	if e != nil {
		return nil, e
	}
	if response.Status != "success" || len(response.Data.Result) > 1 {
		return nil, errors.New("invalid aggregated metrics response")
	}
	out := map[int64]float64{}
	for _, r := range response.Data.Result {
		pairs := r.Values
		if step == 0 {
			pairs = [][]json.RawMessage{r.Value}
		}
		for _, pair := range pairs {
			t, v, e := sample(pair)
			if e != nil {
				return nil, e
			}
			out[t] = v
		}
	}
	return out, nil
}
func (s *Server) utilization(ctx context.Context, ns string, start, end, step, window int64) error {
	// Namespace attribution comes from the exporter's device-to-pod mapping.
	// Divide by 100 exactly once: the source metric is a percentage, API values are ratios.
	selector := fmt.Sprintf(`hcu_utilizationrate{cluster=%s,hcu_pod_namespace=%s}[%ds]`, strconv.Quote(s.cluster), strconv.Quote(ns), window)
	sums, e := s.prom(ctx, "sum(sum_over_time("+selector+"))", start, end, step)
	if e != nil {
		return e
	}
	counts, e := s.prom(ctx, "sum(count_over_time("+selector+"))", start, end, step)
	if e != nil {
		return e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for t, count := range counts {
		sum, ok := sums[t]
		if !ok || count <= 0 {
			continue
		}
		v := sum / count / 100
		if v < 0 || v > 1 {
			return errors.New("utilization outside 0..100 percent")
		}
		hour := t / 3600 * 3600
		if step > 0 {
			hour -= 3600
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO hourly_stats(cluster_name,namespace,hour,avg_utilization,utilization_samples) VALUES($1,$2,$3,$4,$5) ON CONFLICT(cluster_name,namespace,hour) DO UPDATE SET avg_utilization=excluded.avg_utilization,utilization_samples=excluded.utilization_samples,updated_at=now()`, s.cluster, ns, hour, v, int64(count))
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Server) collect(ctx context.Context, backfill bool) error {
	now := time.Now().UTC()
	list, e := s.collectAllocation(ctx, now)
	if e != nil {
		return fmt.Errorf("allocation: %w", e)
	}
	hour := now.Unix() / 3600 * 3600
	for _, v := range list {
		if elapsed := now.Unix() - hour; elapsed > 0 {
			if e = s.utilization(ctx, v.Namespace, 0, now.Unix(), 0, elapsed); e != nil {
				return fmt.Errorf("utilization: %w", e)
			}
		}
		begin := hour - 3600
		if backfill {
			begin = hour - 30*86400 + 3600
		}
		if e = s.utilization(ctx, v.Namespace, begin, hour, 3600, 3600); e != nil {
			return fmt.Errorf("history: %w", e)
		}
	}
	// Keep one year of hourly summaries; minute snapshots only need a week.
	if _, e = s.db.ExecContext(ctx, `DELETE FROM allocation_samples WHERE sample_time < $1`, now.Add(-7*24*time.Hour).Unix()); e != nil {
		return e
	}
	if _, e = s.db.ExecContext(ctx, `DELETE FROM hourly_stats WHERE hour < $1`, now.Add(-366*24*time.Hour).Unix()); e != nil {
		return e
	}
	s.mu.Lock()
	s.lastGood = time.Now()
	s.mu.Unlock()
	return nil
}
func (s *Server) fresh() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.lastGood.IsZero() && time.Since(s.lastGood) < 3*time.Minute
}
func (s *Server) authorize(ctx context.Context, r *http.Request, ns, cluster string) (int, error) {
	headers := http.Header{}
	for _, k := range []string{"Authorization", "Cookie", "UserType"} {
		if v := r.Header.Get(k); v != "" {
			headers.Set(k, v)
		}
	}
	if headers.Get("Authorization") == "" && headers.Get("Cookie") == "" {
		return 401, errors.New("authentication required")
	}
	var ws struct {
		WorkspaceID string `json:"workspaceId"`
		ClusterID   string `json:"clusterId"`
	}
	status, e := readJSON(ctx, s.client, s.safeURL+"/api/v1/workspaces/"+url.PathEscape(ns), headers, &ws)
	if e != nil {
		if status == 401 || status == 403 || status == 404 {
			return status, errors.New("workspace access denied")
		}
		return 502, errors.New("workspace authorization unavailable")
	}
	if ws.WorkspaceID != ns || ws.ClusterID != cluster || cluster != s.cluster {
		return 403, errors.New("workspace cluster mismatch")
	}
	return 200, nil
}

type Query struct {
	Cluster, Namespace, Direction string
	Start, End                    int64
	Page, Size                    int
}

func parseQuery(v url.Values, now time.Time) (q Query, e error) {
	q.Cluster = v.Get("cluster")
	q.Namespace = v.Get("namespace")
	q.Direction = v.Get("order_direction")
	if !validName.MatchString(q.Cluster) || len(q.Cluster) > 63 || !validName.MatchString(q.Namespace) || len(q.Namespace) > 63 {
		return q, errors.New("cluster and namespace are required")
	}
	if q.Direction == "" {
		q.Direction = "desc"
	}
	if q.Direction != "desc" && q.Direction != "asc" {
		return q, errors.New("invalid order_direction")
	}
	if order := v.Get("order_by"); order != "" && order != "time" && order != "stat_hour" {
		return q, errors.New("invalid order_by")
	}
	start, e := time.Parse(time.RFC3339, v.Get("start_time"))
	if e != nil {
		return q, errors.New("invalid start_time")
	}
	end, e := time.Parse(time.RFC3339, v.Get("end_time"))
	if e != nil {
		return q, errors.New("invalid end_time")
	}
	if !start.Before(end) || end.Sub(start) > 31*24*time.Hour || end.After(now.Add(5*time.Minute)) {
		return q, errors.New("time range must be positive, at most 31 days, and not in the future")
	}
	q.Start = start.Unix() / 3600 * 3600
	q.End = end.Unix() / 3600 * 3600
	q.Page = 1
	q.Size = 20
	if raw := v.Get("page"); raw != "" {
		q.Page, e = strconv.Atoi(raw)
		if e != nil {
			return q, errors.New("invalid page")
		}
	}
	if raw := v.Get("page_size"); raw != "" {
		q.Size, e = strconv.Atoi(raw)
		if e != nil {
			return q, errors.New("invalid page_size")
		}
	}
	if q.Page < 1 || q.Page > 10000 || q.Size < 1 || q.Size > 100 {
		return q, errors.New("pagination out of bounds")
	}
	return q, nil
}
func number(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}
func (s *Server) hours(ctx context.Context, q Query) ([]Hour, int, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT hour,avg_utilization,allocation_rate,allocated_gpu_count,total_gpu_capacity,active_workload_count,utilization_samples,allocation_samples FROM hourly_stats WHERE cluster_name=$1 AND namespace=$2 AND hour BETWEEN $3 AND $4 ORDER BY hour`, q.Cluster, q.Namespace, q.Start, q.End)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	found := map[int64]Hour{}
	for rows.Next() {
		var hour int64
		var u, a, n, c sql.NullFloat64
		var w sql.NullInt64
		h := Hour{Cluster: q.Cluster, Namespace: q.Namespace}
		if e = rows.Scan(&hour, &u, &a, &n, &c, &w, &h.UtilSamples, &h.AllocationSamples); e != nil {
			return nil, 0, e
		}
		h.Time = time.Unix(hour, 0).UTC().Format(time.RFC3339)
		h.Utilization = number(u)
		h.Allocation = number(a)
		h.Allocated = number(n)
		h.Capacity = number(c)
		if w.Valid {
			h.Workloads = &w.Int64
		}
		found[hour] = h
	}
	if e = rows.Err(); e != nil {
		return nil, 0, e
	}
	if len(found) == 0 {
		return []Hour{}, 0, nil
	}
	// Explicit nulls retain gaps. No data is synthesized outside actual samples.
	total := int((q.End-q.Start)/3600) + 1
	out := []Hour{}
	for i := (q.Page - 1) * q.Size; i < q.Page*q.Size && i < total; i++ {
		t := q.Start + int64(i)*3600
		if q.Direction == "desc" {
			t = q.End - int64(i)*3600
		}
		h, ok := found[t]
		if !ok {
			h = Hour{Cluster: q.Cluster, Namespace: q.Namespace, Time: time.Unix(t, 0).UTC().Format(time.RFC3339)}
		}
		out = append(out, h)
	}
	return out, total, nil
}
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
func fail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"meta": map[string]any{"code": status, "message": message}, "data": nil})
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if r.URL.Path == "/healthz" {
		writeJSON(w, 200, map[string]string{"status": "ok"})
		return
	}
	if r.URL.Path == "/readyz" {
		if !s.fresh() || s.db.PingContext(ctx) != nil {
			fail(w, 503, "statistics collector not ready")
		} else {
			writeJSON(w, 200, map[string]string{"status": "ready"})
		}
		return
	}
	if r.URL.Path != apiPath {
		fail(w, 404, "not found")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(w, 405, "method not allowed")
		return
	}
	q, e := parseQuery(r.URL.Query(), time.Now())
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if status, e := s.authorize(ctx, r, q.Namespace, q.Cluster); e != nil {
		fail(w, status, e.Error())
		return
	}
	if !s.fresh() {
		fail(w, 503, "statistics collection is stale; retry later")
		return
	}
	hours, total, e := s.hours(ctx, q)
	if e != nil {
		log.Printf("query failed: %v", e)
		fail(w, 503, "statistics database unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"meta": map[string]any{"code": 0, "percent_unit": "ratio", "utilization_scope": "allocated_devices", "history_note": "Unobserved hours and unavailable metrics remain null"}, "data": map[string]any{"data": hours, "total": total, "page": q.Page, "page_size": q.Size}})
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL required")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, e := db.BeginTx(initCtx, nil)
	if e != nil {
		log.Fatal(e)
	}
	if _, e = tx.ExecContext(initCtx, `SELECT pg_advisory_xact_lock(18421118)`); e == nil {
		_, e = tx.ExecContext(initCtx, schema)
	}
	if e != nil {
		_ = tx.Rollback()
		log.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		log.Fatal(e)
	}
	cert, e := os.ReadFile(env("KUBE_CA_FILE", "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"))
	if e != nil {
		log.Fatal(e)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cert) {
		log.Fatal("invalid Kubernetes CA")
	}
	// Never follow redirects with authentication headers.
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client := &http.Client{Timeout: 25 * time.Second, CheckRedirect: noRedirect}
	kube := &http.Client{Timeout: 25 * time.Second, CheckRedirect: noRedirect, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	s := &Server{db: db, client: client, kubeClient: kube, safeURL: env("SAFE_API_URL", "http://primus-safe-apiserver.primus-safe.svc:8088"), vmURL: env("VM_URL", "http://vmselect-robust-vmcluster.primus-robust.svc:8481/select/0/prometheus"), kubeURL: env("KUBE_URL", "https://kubernetes.default.svc"), tokenFile: env("KUBE_TOKEN_FILE", "/var/run/secrets/kubernetes.io/serviceaccount/token"), cluster: env("CLUSTER_NAME", "k8s")}
	go func() {
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		backfill := true
		for {
			callCtx, c := context.WithTimeout(ctx, 50*time.Second)
			e := s.collect(callCtx, backfill)
			c()
			if e != nil {
				log.Printf("collection failed: %v", e)
			} else {
				backfill = false
				log.Print("collection complete")
			}
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
	}()
	srv := &http.Server{Addr: env("LISTEN_ADDR", ":8090"), Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32768}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Print("homepage-stats listening")
	if e = srv.ListenAndServe(); e != nil && !errors.Is(e, http.ErrServerClosed) {
		log.Fatal(e)
	}
}
