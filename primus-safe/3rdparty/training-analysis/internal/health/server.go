package health

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

type Server struct {
	address string
	leader  atomic.Bool
	workers atomic.Int64
	started atomic.Int64
}

func New(address string) *Server { return &Server{address: address} }

func (s *Server) SetLeader(value bool) { s.leader.Store(value) }
func (s *Server) SetWorkers(value int) { s.workers.Store(int64(value)) }

func (s *Server) Run(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/livez", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !s.leader.Load() || s.workers.Load() < 1 {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		leader := 0
		if s.leader.Load() {
			leader = 1
		}
		_, _ = fmt.Fprintf(w, "# HELP training_analysis_leader Whether this process owns the leader lease.\n# TYPE training_analysis_leader gauge\ntraining_analysis_leader %d\n", leader)
		_, _ = fmt.Fprintf(w, "# HELP training_analysis_parser_workers Number of supervised Python parser children.\n# TYPE training_analysis_parser_workers gauge\ntraining_analysis_parser_workers %d\n", s.workers.Load())
		_, _ = fmt.Fprintf(w, "# HELP training_analysis_started_timestamp_seconds Process start time.\n# TYPE training_analysis_started_timestamp_seconds gauge\ntraining_analysis_started_timestamp_seconds %d\n", s.started.Load())
	})
	server := &http.Server{Addr: s.address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	s.started.Store(time.Now().Unix())
	errs := make(chan error, 1)
	go func() { errs <- server.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errs:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}
