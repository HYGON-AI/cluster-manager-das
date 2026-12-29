package timezone

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestInBeijingUsesUTCPlusEightAndPersistsOffset(t *testing.T) {
	value := InBeijing(time.Date(2026, 8, 12, 1, 46, 4, 0, time.UTC))
	_, offset := value.Zone()
	if offset != 8*60*60 {
		t.Fatalf("unexpected offset: %d", offset)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), "+08:00") {
		t.Fatalf("timestamp was not persisted in Beijing time: %s", encoded)
	}
}

// Kubernetes metav1.Time deliberately canonicalizes its JSON representation
// to UTC. Node Agent passes the same instant in Beijing time, while status.sh
// converts this API-owned standard field back to +08:00 for operators.
func TestKubernetesMetav1TimeCanonicalizesJSONToUTC(t *testing.T) {
	value := metav1.NewTime(InBeijing(time.Date(2026, 8, 12, 1, 46, 4, 0, time.UTC)))
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `"2026-08-12T01:46:04Z"` {
		t.Fatalf("unexpected Kubernetes metav1.Time JSON: %s", encoded)
	}
}

func TestZeroTimeRemainsZero(t *testing.T) {
	if value := InBeijing(time.Time{}); !value.IsZero() {
		t.Fatalf("zero time changed: %v", value)
	}
}
