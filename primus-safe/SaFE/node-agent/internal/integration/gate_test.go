package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/monitors"
)

func testPolicy(t *testing.T) (string, string) {
	t.Helper()
	configDir := filepath.Clean(filepath.Join("..", "..", "config"))
	data, err := os.ReadFile(filepath.Join(configDir, "fault-policy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var policy struct {
		Policies           map[string]json.RawMessage `json:"policies"`
		ScriptPolicyDigest string                     `json:"scriptPolicyDigest"`
	}
	if err := json.Unmarshal(data, &policy); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(t.TempDir(), "live-policy")
	if err := os.MkdirAll(live, 0700); err != nil {
		t.Fatal(err)
	}
	for name, raw := range policy.Policies {
		if err := os.WriteFile(filepath.Join(live, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := monitors.ValidateIntegratedPolicyDirectory(live, policy.ScriptPolicyDigest); err != nil {
		t.Fatal(err)
	}
	return live, policy.ScriptPolicyDigest
}

func validDocument(digest, phase string) GateDocument {
	document := GateDocument{
		SchemaVersion: GateSchemaV1, AttemptID: "attempt-1", Phase: phase,
		ExpiresAt: time.Now().Add(time.Minute).Format(time.RFC3339Nano), ClusterUID: "cluster",
		LockToken: "lock-token", ScriptPolicyDigest: digest,
		CanaryReceiptDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		TargetNodes:         []string{"n1"},
		ResourceManager: ResourceManagerIdentity{Name: "rm", UID: "rm-uid", Generation: "7",
			TemplateHash: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Images:       []string{"container:rm=image@sha256:digest"}},
		DaemonSet: DaemonSetIdentity{Name: "primus-safe-node-agent", UID: "ds-uid"},
		Runtime: RuntimeIdentity{ImageReference: "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
			BuildDigest:  "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
			SourceDigest: "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			ImageIDs:     map[string]string{"n1": "docker-pullable://image@sha256:id"}},
	}
	if phase == PhaseCommitted {
		document.ExpiresAt = ""
	}
	return document
}

func writeDocument(t *testing.T, path string, document GateDocument) {
	t.Helper()
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyIsValidButInertAndActiveAuthorizes(t *testing.T) {
	live, digest := testPolicy(t)
	consumer := filepath.Join(t.TempDir(), "consumer-ready.json")
	document := validDocument(digest, PhaseVerify)
	writeDocument(t, consumer, document)
	gate := NewGate(live, consumer, digest, "rm-uid", "7", nil)
	if err := gate.Validate(); err != nil {
		t.Fatalf("valid verify gate rejected: %v", err)
	}
	if err := gate.Check(); err == nil {
		t.Fatal("verify phase authorized monitor execution")
	}
	document.Phase = PhaseActive
	writeDocument(t, consumer, document)
	if err := gate.Check(); err != nil {
		t.Fatalf("active gate did not authorize work: %v", err)
	}
}

func TestExpiredAndDriftedGateFailClosed(t *testing.T) {
	live, digest := testPolicy(t)
	consumer := filepath.Join(t.TempDir(), "consumer-ready.json")
	document := validDocument(digest, PhaseActive)
	document.ExpiresAt = time.Now().Add(-time.Second).Format(time.RFC3339Nano)
	writeDocument(t, consumer, document)
	gate := NewGate(live, consumer, digest, "rm-uid", "7", nil)
	if err := gate.Check(); err == nil {
		t.Fatal("expired active gate authorized work")
	}
	document = validDocument(digest, PhaseCommitted)
	document.ResourceManager.Generation = "8"
	writeDocument(t, consumer, document)
	if err := gate.Check(); err == nil {
		t.Fatal("resource-manager generation drift was accepted")
	}
}

func TestCommittedGateHasNoExpiryAndStillValidatesPolicy(t *testing.T) {
	live, digest := testPolicy(t)
	consumer := filepath.Join(t.TempDir(), "consumer-ready.json")
	document := validDocument(digest, PhaseCommitted)
	writeDocument(t, consumer, document)
	gate := NewGate(live, consumer, digest, "rm-uid", "7", nil)
	if err := gate.Check(); err != nil {
		t.Fatalf("committed gate rejected: %v", err)
	}
	document.ExpiresAt = time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	writeDocument(t, consumer, document)
	if err := gate.Check(); err == nil {
		t.Fatal("committed gate with expiry was accepted")
	}
}
