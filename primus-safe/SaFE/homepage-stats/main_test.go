package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func container(n string) Container {
	c := Container{}
	c.Resources.Requests = map[string]string{resource: n}
	return c
}
func TestPodEffectiveRequests(t *testing.T) {
	tests := []struct {
		name       string
		apps, init []Container
		overhead   string
		want       float64
	}{
		{"app sum", []Container{container("2"), container("3")}, nil, "", 5},
		{"peak init", []Container{container("2")}, []Container{container("8"), container("3")}, "", 8},
		{"restartable init", []Container{container("2")}, []Container{func() Container { c := container("1"); c.RestartPolicy = "Always"; return c }(), container("5")}, "1", 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Pod{}
			p.Spec.Containers = tt.apps
			p.Spec.InitContainers = tt.init
			p.Spec.Overhead = map[string]string{resource: tt.overhead}
			n, e := podRequest(p)
			if e != nil || n != tt.want {
				t.Fatalf("got %v %v", n, e)
			}
		})
	}
	c := container("-1")
	if _, e := containerRequest(c); e == nil {
		t.Fatal("negative quantity accepted")
	}
	c = Container{}
	c.Resources.Limits = map[string]string{resource: "8"}
	if n, e := containerRequest(c); e != nil || n != 8 {
		t.Fatal("limits fallback failed")
	}
}
func TestSnapshotScopingAndDedup(t *testing.T) {
	w := Workspace{Metadata: Metadata{Name: "ws"}}
	w.Spec.Cluster = "k8s"
	other := w
	other.Metadata.Name = "other"
	other.Spec.Cluster = "other-cluster"
	node := Node{Metadata: Metadata{Labels: map[string]string{workspaceLabel: "ws"}}}
	node.Status.Allocatable = map[string]string{resource: "16"}
	p := Pod{Metadata: Metadata{Namespace: "ws", UID: "uid1", Labels: map[string]string{workloadLabel: "job"}}}
	p.Spec.NodeName = "node"
	p.Spec.Containers = []Container{container("4")}
	p.Status.Phase = "Running"
	p2 := p
	p2.Metadata.UID = "uid2"
	done := p
	done.Status.Phase = "Succeeded"
	pending := p
	pending.Spec.NodeName = ""
	elsewhere := p
	elsewhere.Metadata.Namespace = "other"
	out, e := snapshots([]Workspace{w, other}, []Node{node}, []Pod{p, p2, done, pending, elsewhere}, "k8s")
	if e != nil || len(out) != 1 || out[0].Allocated != 8 || out[0].Capacity != 16 || out[0].Workloads != 1 {
		t.Fatalf("%+v %v", out, e)
	}
}
func validQuery() url.Values {
	now := time.Now().UTC()
	return url.Values{"cluster": {"k8s"}, "namespace": {"ws"}, "start_time": {now.Add(-24 * time.Hour).Format(time.RFC3339)}, "end_time": {now.Format(time.RFC3339)}}
}
func TestQueryValidation(t *testing.T) {
	for _, tt := range []struct{ k, v string }{{"namespace", ""}, {"namespace", "a\"}"}, {"cluster", "../x"}, {"start_time", "bad"}, {"end_time", "2040-01-01T00:00:00Z"}, {"page", "-1"}, {"page_size", "101"}, {"order_direction", "desc;drop"}, {"order_by", "namespace"}} {
		t.Run(tt.k+tt.v, func(t *testing.T) {
			v := validQuery()
			v.Set(tt.k, tt.v)
			if _, e := parseQuery(v, time.Now()); e == nil {
				t.Fatal("invalid query accepted")
			}
		})
	}
	v := validQuery()
	v.Set("start_time", time.Now().Add(-32*24*time.Hour).UTC().Format(time.RFC3339))
	if _, e := parseQuery(v, time.Now()); e == nil {
		t.Fatal("unbounded query accepted")
	}
	v = validQuery()
	q, e := parseQuery(v, time.Now())
	if e != nil || q.Page != 1 || q.Size != 20 || q.Start%3600 != 0 {
		t.Fatalf("%+v %v", q, e)
	}
}
func TestAuthorizationAndStaleAPI(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("UserId") != "" {
			t.Error("untrusted identity forwarded")
		}
		if r.Header.Get("Authorization") != "Bearer valid" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path != "/api/v1/workspaces/ws" {
			w.WriteHeader(403)
			return
		}
		writeJSON(w, 200, map[string]string{"workspaceId": "ws", "clusterId": "k8s"})
	}))
	defer upstream.Close()
	s := &Server{client: upstream.Client(), safeURL: upstream.URL, cluster: "k8s"}
	for _, tt := range []struct {
		token, ns, cluster string
		want               int
	}{{"", "ws", "k8s", 401}, {"bad", "ws", "k8s", 401}, {"valid", "other", "k8s", 403}, {"valid", "ws", "other", 403}, {"valid", "ws", "k8s", 200}} {
		r := httptest.NewRequest("GET", "/", nil)
		if tt.token != "" {
			r.Header.Set("Authorization", "Bearer "+tt.token)
		}
		r.Header.Set("UserId", "forged-admin")
		status, _ := s.authorize(context.Background(), r, tt.ns, tt.cluster)
		if status != tt.want {
			t.Fatalf("auth got %d want %d", status, tt.want)
		}
	}
	r := httptest.NewRequest("GET", apiPath+"?"+validQuery().Encode(), nil)
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatalf("stale data served: %d", w.Code)
	}
}
func TestPrometheusParsing(t *testing.T) {
	for _, body := range []string{`<html>wrong route</html>`, `{"status":"error","data":{}}`, `{"status":"success","data":{"result":[{"value":[1,"NaN"]}]}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		s := Server{client: server.Client(), vmURL: server.URL}
		if _, e := s.prom(context.Background(), "q", 0, 1, 0); e == nil {
			t.Errorf("accepted %s", body)
		}
		server.Close()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	defer server.Close()
	s := Server{client: server.Client(), vmURL: server.URL}
	data, e := s.prom(context.Background(), "q", 0, 1, 0)
	if e != nil || len(data) != 0 {
		t.Fatal("empty series must remain absent")
	}
}

func TestDatabaseAndCollectorIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required for PostgreSQL integration")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx := context.Background()
	if _, e = db.ExecContext(ctx, schema); e != nil {
		t.Fatal(e)
	}
	ns := "stats-integration-test"
	cleanup := func() {
		_, _ = db.Exec(`DELETE FROM allocation_samples WHERE namespace=$1`, ns)
		_, _ = db.Exec(`DELETE FROM hourly_stats WHERE namespace=$1`, ns)
	}
	cleanup()
	defer cleanup()
	kube := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/hygon.com/v1/workspaces":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"` + ns + `"},"spec":{"cluster":"k8s"}}]}`))
		case "/api/v1/nodes":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"labels":{"primus-safe.workspace.id":"` + ns + `"}},"status":{"allocatable":{"hygon.com/hcu":"16"}}}]}`))
		case "/api/v1/pods":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"namespace":"` + ns + `","uid":"uid","labels":{"primus-safe.workload.id":"job"}},"spec":{"nodeName":"n","containers":[{"resources":{"requests":{"hygon.com/hcu":"8"}}}]},"status":{"phase":"Running"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer kube.Close()
	token := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(token, []byte("unit-test-token"), 0600)
	s := &Server{db: db, kubeClient: kube.Client(), kubeURL: kube.URL, tokenFile: token, cluster: "k8s"}
	now := time.Now().UTC().Truncate(time.Hour).Add(2 * time.Minute)
	for i := 0; i < 2; i++ {
		if _, e = s.collectAllocation(ctx, now.Add(time.Duration(i)*time.Minute)); e != nil {
			t.Fatal(e)
		}
	}
	// Retry of the same minute is idempotent, not an extra weighted sample.
	if _, e = s.collectAllocation(ctx, now); e != nil {
		t.Fatal(e)
	}
	q := Query{Cluster: "k8s", Namespace: ns, Start: now.Unix() / 3600 * 3600, End: now.Unix() / 3600 * 3600, Page: 1, Size: 20, Direction: "desc"}
	rows, _, e := s.hours(ctx, q)
	if e != nil || len(rows) != 1 {
		t.Fatalf("%+v %v", rows, e)
	}
	row := rows[0]
	if row.Utilization != nil || row.Allocation == nil || *row.Allocation != 0.5 || *row.Workloads != 1 || row.AllocationSamples != 2 {
		t.Fatalf("unexpected aggregation %+v", row)
	}
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := "80"
		if strings.Contains(r.URL.Query().Get("query"), "count_over_time") {
			value = "4"
		}
		writeJSON(w, 200, map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{map[string]any{"value": []any{now.Unix(), value}}}}})
	}))
	defer prom.Close()
	s.client = prom.Client()
	s.vmURL = prom.URL
	if e = s.utilization(ctx, ns, 0, now.Unix(), 0, 120); e != nil {
		t.Fatal(e)
	}
	rows, _, _ = s.hours(ctx, q)
	if rows[0].Utilization == nil || *rows[0].Utilization != 0.2 || rows[0].UtilSamples != 4 {
		t.Fatal("sample weighted utilization failed")
	}
	// Extend the query, verifying pagination, explicit gaps, and last page.
	q.Start -= 167 * 3600
	seen := map[string]bool{}
	for page := 1; page <= 9; page++ {
		q.Page = page
		rows, total, e := s.hours(ctx, q)
		if e != nil || total != 168 {
			t.Fatalf("page %d: %d %v", page, total, e)
		}
		for _, r := range rows {
			if seen[r.Time] {
				t.Fatal("duplicate hour")
			}
			seen[r.Time] = true
		}
	}
	if len(seen) != 168 {
		t.Fatalf("truncated: %d", len(seen))
	}
	q.Page = 10
	rows, _, _ = s.hours(ctx, q)
	if len(rows) != 0 {
		t.Fatal("invalid tail")
	}
	raw, _ := json.Marshal(rows)
	if string(raw) != "[]" {
		t.Fatal("empty response must be []")
	}
}
