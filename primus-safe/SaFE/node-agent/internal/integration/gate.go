package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/monitors"
)

const (
	GateSchemaV1   = "primus-safe.node-agent.integration-gate/v1"
	PhaseVerify    = "verify"
	PhaseActive    = "active"
	PhaseCommitted = "committed"
)

var ErrNotAuthorized = errors.New("integrated gate does not authorize monitor execution or Node mutation")

var sha256Identity = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type ResourceManagerIdentity struct {
	Name         string   `json:"name"`
	UID          string   `json:"uid"`
	Generation   string   `json:"generation"`
	TemplateHash string   `json:"templateHash"`
	Images       []string `json:"images"`
}

type DaemonSetIdentity struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
}

type RuntimeIdentity struct {
	ImageReference string            `json:"imageReference"`
	BuildDigest    string            `json:"buildDigest"`
	SourceDigest   string            `json:"sourceDigest"`
	ImageIDs       map[string]string `json:"imageIDs"`
}

type GateDocument struct {
	SchemaVersion       string                  `json:"schemaVersion"`
	AttemptID           string                  `json:"attemptId"`
	Phase               string                  `json:"phase"`
	ExpiresAt           string                  `json:"expiresAt,omitempty"`
	ClusterUID          string                  `json:"clusterUID"`
	LockToken           string                  `json:"lockToken"`
	ScriptPolicyDigest  string                  `json:"scriptPolicyDigest"`
	CanaryReceiptDigest string                  `json:"canaryReceiptDigest"`
	TargetNodes         []string                `json:"targetNodes"`
	ResourceManager     ResourceManagerIdentity `json:"resourceManager"`
	DaemonSet           DaemonSetIdentity       `json:"daemonSet"`
	Runtime             RuntimeIdentity         `json:"runtime"`
}

type RuntimeObservation struct {
	GateUID             string `json:"gateUID,omitempty"`
	GateResourceVersion string `json:"gateResourceVersion,omitempty"`
	PodName             string `json:"podName,omitempty"`
	PodUID              string `json:"podUID,omitempty"`
	NodeName            string `json:"nodeName,omitempty"`
	ImageID             string `json:"imageID,omitempty"`
	ResourceManagerUID  string `json:"resourceManagerUID,omitempty"`
}

type RuntimeVerifier interface {
	Verify(context.Context, GateDocument, []byte) (RuntimeObservation, error)
}

type Capability struct {
	SchemaVersion       string             `json:"schemaVersion"`
	Valid               bool               `json:"valid"`
	Authorized          bool               `json:"authorized"`
	Phase               string             `json:"phase,omitempty"`
	AttemptID           string             `json:"attemptId,omitempty"`
	CanaryReceiptDigest string             `json:"canaryReceiptDigest,omitempty"`
	BuildDigest         string             `json:"buildDigest,omitempty"`
	SourceDigest        string             `json:"sourceDigest,omitempty"`
	Observation         RuntimeObservation `json:"observation"`
	ValidatedAt         time.Time          `json:"validatedAt,omitempty"`
	Error               string             `json:"error,omitempty"`
}

type Gate struct {
	livePolicyPath     string
	consumerPath       string
	expectedDigest     string
	expectedClusterUID string
	expectedLockToken  string
	expectedUID        string
	expectedGeneration string
	health             *health.Registry
	verifier           RuntimeVerifier

	mu         sync.RWMutex
	document   GateDocument
	capability Capability
	ready      bool
	lastErr    error
}

// NewGate retains a filesystem-only constructor for unit tests. Runtime
// integrated Pods use NewRuntimeGate so API identity is also proved.
func NewGate(livePolicyPath, consumerPath, digest, uid, generation string, registry *health.Registry) *Gate {
	return newGate(livePolicyPath, consumerPath, digest, "", "", uid, generation, registry, nil)
}

func NewRuntimeGate(livePolicyPath, consumerPath, digest, clusterUID, lockToken, uid, generation string,
	registry *health.Registry, verifier RuntimeVerifier) *Gate {
	return newGate(livePolicyPath, consumerPath, digest, clusterUID, lockToken, uid, generation, registry, verifier)
}

func newGate(livePolicyPath, consumerPath, digest, clusterUID, lockToken, uid, generation string,
	registry *health.Registry, verifier RuntimeVerifier) *Gate {
	g := &Gate{
		livePolicyPath: livePolicyPath, consumerPath: consumerPath, expectedDigest: digest,
		expectedClusterUID: clusterUID, expectedLockToken: lockToken,
		expectedUID: uid, expectedGeneration: generation, health: registry, verifier: verifier,
	}
	g.capability.SchemaVersion = GateSchemaV1
	if registry != nil {
		registry.SetReady("integrated_consumer", false)
	}
	return g
}

func decodeDocument(data []byte) (GateDocument, error) {
	var value GateDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, fmt.Errorf("parse integrated gate: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return value, fmt.Errorf("parse integrated gate: multiple JSON values")
		}
		return value, fmt.Errorf("parse integrated gate trailing data: %w", err)
	}
	return value, nil
}

func (g *Gate) validateDocument(value GateDocument, now time.Time) error {
	if value.SchemaVersion != GateSchemaV1 {
		return fmt.Errorf("unsupported integrated gate schema %q", value.SchemaVersion)
	}
	if value.AttemptID == "" || !sha256Identity.MatchString(value.CanaryReceiptDigest) {
		return fmt.Errorf("integrated gate attempt/canary receipt identity is empty")
	}
	if value.ClusterUID == "" || value.LockToken == "" || !sha256Identity.MatchString(value.ScriptPolicyDigest) {
		return fmt.Errorf("integrated gate cluster/fence/policy identity is invalid")
	}
	if value.ScriptPolicyDigest != g.expectedDigest || value.ResourceManager.UID != g.expectedUID ||
		value.ResourceManager.Generation != g.expectedGeneration {
		return fmt.Errorf("integrated gate does not match policy digest/resource-manager UID/generation")
	}
	if g.expectedClusterUID != "" && value.ClusterUID != g.expectedClusterUID {
		return fmt.Errorf("integrated gate cluster UID mismatch")
	}
	if g.expectedLockToken != "" && value.LockToken != g.expectedLockToken {
		return fmt.Errorf("integrated gate fencing token mismatch")
	}
	if len(value.TargetNodes) == 0 || value.ResourceManager.Name == "" || value.ResourceManager.TemplateHash == "" ||
		len(value.ResourceManager.Images) == 0 || value.DaemonSet.Name == "" || value.DaemonSet.UID == "" || value.Runtime.ImageReference == "" ||
		!sha256Identity.MatchString(value.Runtime.BuildDigest) || !sha256Identity.MatchString(value.Runtime.SourceDigest) || len(value.Runtime.ImageIDs) == 0 {
		return fmt.Errorf("integrated gate runtime identity is incomplete")
	}
	seenTargets := make(map[string]struct{}, len(value.TargetNodes))
	for _, node := range value.TargetNodes {
		if node == "" {
			return fmt.Errorf("integrated gate has an empty target Node")
		}
		if _, duplicate := seenTargets[node]; duplicate {
			return fmt.Errorf("integrated gate has duplicate target Node %s", node)
		}
		seenTargets[node] = struct{}{}
		if value.Runtime.ImageIDs[node] == "" {
			return fmt.Errorf("integrated gate has no runtime imageID for target Node %s", node)
		}
	}
	if len(seenTargets) != len(value.Runtime.ImageIDs) {
		return fmt.Errorf("integrated gate runtime imageID map contains a non-target Node")
	}
	switch value.Phase {
	case PhaseVerify, PhaseActive:
		if value.ExpiresAt == "" {
			return fmt.Errorf("expiring integrated gate phase %s has no expiresAt", value.Phase)
		}
		expiresAt, err := time.Parse(time.RFC3339Nano, value.ExpiresAt)
		if err != nil {
			return fmt.Errorf("parse integrated gate expiry: %w", err)
		}
		if !now.Before(expiresAt) {
			return fmt.Errorf("integrated gate phase %s expired at %s", value.Phase, value.ExpiresAt)
		}
	case PhaseCommitted:
		if value.ExpiresAt != "" {
			return fmt.Errorf("committed integrated gate must not carry expiresAt")
		}
	default:
		return fmt.Errorf("unsupported integrated gate phase %q", value.Phase)
	}
	return nil
}

// Validate performs fresh filesystem and API reads. Verify is a valid inert
// phase, but it deliberately does not make the Agent Ready or authorize work.
func (g *Gate) Validate() error {
	now := time.Now()
	err := monitors.ValidateIntegratedPolicyDirectory(g.livePolicyPath, g.expectedDigest)
	var value GateDocument
	var observation RuntimeObservation
	var raw []byte
	if err == nil {
		raw, err = os.ReadFile(g.consumerPath)
		if err != nil {
			err = fmt.Errorf("read integrated gate: %w", err)
		}
	}
	if err == nil {
		value, err = decodeDocument(raw)
	}
	if err == nil {
		err = g.validateDocument(value, now)
	}
	if err == nil && g.verifier != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		observation, err = g.verifier.Verify(ctx, value, raw)
		cancel()
	}
	authorized := err == nil && (value.Phase == PhaseActive || value.Phase == PhaseCommitted)
	capability := Capability{
		SchemaVersion: GateSchemaV1, Valid: err == nil, Authorized: authorized,
		Phase: value.Phase, AttemptID: value.AttemptID, CanaryReceiptDigest: value.CanaryReceiptDigest,
		BuildDigest: value.Runtime.BuildDigest, SourceDigest: value.Runtime.SourceDigest,
		Observation: observation, ValidatedAt: now,
	}
	if err != nil {
		capability.Error = err.Error()
	}
	g.mu.Lock()
	g.document = value
	g.capability = capability
	g.ready = authorized
	g.lastErr = err
	g.mu.Unlock()
	if g.health != nil {
		g.health.SetReady("integrated_consumer", authorized)
	}
	return err
}

// Check is called immediately before every Node mutation and monitor script.
func (g *Gate) Check() error {
	if err := g.Validate(); err != nil {
		return err
	}
	g.mu.RLock()
	phase := g.document.Phase
	g.mu.RUnlock()
	if phase != PhaseActive && phase != PhaseCommitted {
		return fmt.Errorf("%w: current phase is %s", ErrNotAuthorized, phase)
	}
	return nil
}

func (g *Gate) Ready() (bool, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.ready, g.lastErr
}

func (g *Gate) Capability() any {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.capability
}

func (g *Gate) WaitAuthorized(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if err := g.Check(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Start watches both projected ConfigMaps. Initial invalid/verify state is not
// a process failure: the Pod stays live and inert so the installer can inspect
// capabilities and activate it. Every write remains independently gated.
func (g *Gate) Start(ctx context.Context) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	directories := map[string]struct{}{
		filepath.Clean(g.livePolicyPath):             {},
		filepath.Clean(filepath.Dir(g.consumerPath)): {},
	}
	for directory := range directories {
		if err := watcher.Add(directory); err != nil {
			watcher.Close()
			return err
		}
	}
	if err := g.Validate(); err != nil {
		klog.InfoS("integrated gate starts inert", "reason", err)
	}
	go func() {
		defer watcher.Close()
		var debounce <-chan time.Time
		revalidate := time.NewTicker(5 * time.Second)
		defer revalidate.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-watcher.Events:
				if !ok {
					g.markInvalid(fmt.Errorf("integrated gate watch event channel closed"))
					return
				}
				debounce = time.After(250 * time.Millisecond)
			case watchErr, ok := <-watcher.Errors:
				if !ok {
					g.markInvalid(fmt.Errorf("integrated gate watch error channel closed"))
					return
				}
				if watchErr != nil {
					g.markInvalid(watchErr)
				}
			case <-revalidate.C:
				if validateErr := g.Validate(); validateErr != nil {
					klog.ErrorS(validateErr, "integrated gate periodic validation failed; Agent remains inert")
				}
			case <-debounce:
				debounce = nil
				if validateErr := g.Validate(); validateErr != nil {
					klog.ErrorS(validateErr, "integrated gate became invalid; Agent remains inert")
				}
			}
		}
	}()
	return nil
}

func (g *Gate) markInvalid(err error) {
	g.mu.Lock()
	g.ready = false
	g.lastErr = err
	g.capability.Valid = false
	g.capability.Authorized = false
	g.capability.Error = strings.TrimSpace(err.Error())
	g.capability.ValidatedAt = time.Now()
	g.mu.Unlock()
	if g.health != nil {
		g.health.SetReady("integrated_consumer", false)
	}
}
