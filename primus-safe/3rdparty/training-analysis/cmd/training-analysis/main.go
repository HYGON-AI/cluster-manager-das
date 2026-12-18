package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"

	"training-analysis/internal/config"
	"training-analysis/internal/controller"
	"training-analysis/internal/health"
	"training-analysis/internal/kube"
	"training-analysis/internal/logsource"
	"training-analysis/internal/model"
	"training-analysis/internal/parser"
)

func main() {
	kubeconfig := flag.String("kubeconfig", "", "optional out-of-cluster kubeconfig")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}
	restConfig, err := kube.BuildConfig(*kubeconfig)
	if err != nil {
		log.Fatalf("Kubernetes: %v", err)
	}
	store, err := kube.NewFromConfig(restConfig, cfg.PodsPerShard, cfg.Retention)
	if err != nil {
		log.Fatalf("Kubernetes clients: %v", err)
	}
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		log.Fatalf("leader election client: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	parserPool := parser.NewPool(cfg.ParserCommand)
	if err := parserPool.Start(ctx, 1); err != nil {
		log.Fatalf("parser startup: %v", err)
	}
	defer parserPool.Close()
	source := logsource.NewRobust(cfg.RobustEndpoint, cfg.IndexPrefix, cfg.PageSize, cfg.MaxDocumentBytes, cfg.MaxResponseBytes, cfg.ScrollTTL)
	namespace := env("POD_NAMESPACE", "training-analysis")
	identity := env("POD_NAME", hostname())
	runner := controller.New(cfg, store, source, parserPool, identity)
	healthServer := health.New(cfg.HealthAddress)
	healthServer.SetWorkers(parserPool.WorkerCount())
	go func() {
		if err := healthServer.Run(ctx); err != nil && ctx.Err() == nil {
			log.Printf("health server: %v", err)
			cancel()
		}
	}()

	lock := &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Name: "training-analysis-leader", Namespace: namespace},
		Client:     clientset.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{Identity: identity},
	}
	log.Printf("training-analysis starting: protocol=%s hang=%s drain=%s endpoint=%s", model.ProtocolVersion, cfg.HangThreshold, cfg.DrainSilence, cfg.RobustEndpoint)
	leaderelection.RunOrDie(ctx, leaderelection.LeaderElectionConfig{
		Lock: lock, LeaseDuration: 30 * time.Second, RenewDeadline: 20 * time.Second, RetryPeriod: 5 * time.Second,
		ReleaseOnCancel: true, Name: "training-analysis",
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(leaderCtx context.Context) {
				healthServer.SetLeader(true)
				if err := runner.Run(leaderCtx); err != nil && leaderCtx.Err() == nil {
					log.Printf("controller stopped: %v", err)
				}
			},
			OnStoppedLeading: func() { healthServer.SetLeader(false); log.Printf("leadership lost") },
			OnNewLeader: func(value string) {
				if value != identity {
					log.Printf("new leader: %s", value)
				}
			},
		},
	})
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func hostname() string {
	value, err := os.Hostname()
	if err != nil {
		return fmt.Sprintf("training-analysis-%d", time.Now().UnixNano())
	}
	return value
}
