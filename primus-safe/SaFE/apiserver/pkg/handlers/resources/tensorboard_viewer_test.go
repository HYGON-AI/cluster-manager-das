package resources

import (
	"net/http"
	"strings"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/spf13/viper"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestTensorBoardRouteAndViewerCSP(t *testing.T) {
	a, err := newTensorBoardPathPrefix()
	if err != nil {
		t.Fatal(err)
	}
	b, err := newTensorBoardPathPrefix()
	if err != nil {
		t.Fatal(err)
	}
	if a == b || !strings.HasPrefix(a, "/sessions/") || len(strings.TrimPrefix(a, "/sessions/")) != 32 {
		t.Fatalf("routes must be unique 128-bit values: %q %q", a, b)
	}
	viper.Set("tensorboard.safe_public_origin", "http://safe.example:32494")
	t.Cleanup(viper.Reset)
	header := http.Header{}
	setViewerHeaders(header)
	csp := header.Get("Content-Security-Policy")
	for _, required := range []string{"style-src 'self' 'unsafe-inline'", "img-src 'self' data: blob:", "font-src 'self' data: blob:", "worker-src 'self' blob:", "form-action 'none'", "frame-ancestors http://safe.example:32494"} {
		if !strings.Contains(csp, required) {
			t.Fatalf("CSP missing %q: %s", required, csp)
		}
	}
}

func TestCanonicalViewerPath(t *testing.T) {
	tests := []struct {
		path string
		ok   bool
	}{
		{"/sessions/abc", true}, {"/sessions/abc/", true}, {"/sessions/abc/data/plugin", true},
		{"/sessions/abcd/", false}, {"/sessions/abc/../other", false}, {"/sessions/abc/%2fapi", false}, {"/sessions/abc/\\api", false},
	}
	for _, tt := range tests {
		if got := canonicalViewerPath(tt.path, "abc"); got != tt.ok {
			t.Errorf("%q=%v want %v", tt.path, got, tt.ok)
		}
	}
}

func TestAllowedTensorBoardProxyMethod(t *testing.T) {
	tests := []struct {
		method string
		want   bool
	}{
		{http.MethodGet, true},
		{http.MethodHead, true},
		{http.MethodOptions, true},
		{http.MethodPost, true},
		{http.MethodPut, false},
		{http.MethodPatch, false},
		{http.MethodDelete, false},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			if got := allowedTensorBoardProxyMethod(tt.method); got != tt.want {
				t.Fatalf("allowedTensorBoardProxyMethod(%q)=%v want %v", tt.method, got, tt.want)
			}
		})
	}
}

func TestTensorBoardServiceTarget(t *testing.T) {
	session := &v1.TensorBoardSession{ObjectMeta: metav1.ObjectMeta{UID: types.UID("session-uid")}, Status: v1.TensorBoardSessionStatus{ServiceUID: "service-uid"}}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{UID: types.UID("service-uid"), Labels: map[string]string{"primus-safe.tensorboard/session-uid": "session-uid"}}, Spec: corev1.ServiceSpec{ClusterIP: "10.96.1.25", Ports: []corev1.ServicePort{{Name: "http", Port: 6006}}}}
	target, err := tensorBoardServiceTarget(service, session)
	if err != nil {
		t.Fatal(err)
	}
	if target.String() != "http://10.96.1.25:6006" {
		t.Fatalf("unexpected target %q", target.String())
	}
	service.UID = types.UID("other-service")
	if _, err = tensorBoardServiceTarget(service, session); err == nil {
		t.Fatal("service UID mismatch must be rejected")
	}
}
