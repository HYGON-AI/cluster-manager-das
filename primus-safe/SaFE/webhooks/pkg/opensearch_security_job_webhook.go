// Modified by Hygon Information Technology Co., Ltd., 2026.

package webhooks

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	admissionv1 "k8s.io/api/admission/v1"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

type openSearchSecurityJobMutator struct {
	decoder admission.Decoder
	key     string
	value   string
}

func (m *openSearchSecurityJobMutator) Handle(_ context.Context, req admission.Request) admission.Response {
	if req.Operation != admissionv1.Create || req.Namespace != "primus-robust" || req.Resource.Group != "batch" || req.Resource.Resource != "jobs" {
		return admission.Allowed("")
	}
	job := &batchv1.Job{}
	if err := m.decoder.Decode(req, job); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	owner := metav1.GetControllerOf(job)
	if job.Name != "primus-robust-logs-securityconfig-update" || owner == nil || owner.Name != "primus-robust-logs" ||
		owner.Kind != "OpenSearchCluster" || !strings.HasPrefix(owner.APIVersion, "opensearch.opster.io/") {
		return admission.Allowed("")
	}
	selector := job.Spec.Template.Spec.NodeSelector
	if current, exists := selector[m.key]; exists {
		if current != m.value {
			return admission.Denied("OpenSearch security Job conflicts with the installation node selector")
		}
		return admission.Allowed("")
	}
	if selector == nil {
		selector = make(map[string]string, 1)
		job.Spec.Template.Spec.NodeSelector = selector
	}
	selector[m.key] = m.value
	mutated, err := json.Marshal(job)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	return admission.PatchResponseFromRaw(req.Object.Raw, mutated)
}
