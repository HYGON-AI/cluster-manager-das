package controller

import (
	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

func prepareRaySuccessReview(identity model.WorkloadIdentity, state *kube.SessionState) {
	if identity.JobKind != "RayJob" || identity.RaySubmissionID == "" || identity.RayClusterName == "" {
		return
	}
	old := state.RaySuccessReview
	if old == nil || old.SubmissionID != identity.RaySubmissionID || old.RayClusterName != identity.RayClusterName {
		state.RaySuccessReview = &kube.RaySuccessReview{Version: 1, SubmissionID: identity.RaySubmissionID, RayClusterName: identity.RayClusterName, NativeRetries: identity.RayNativeRetries}
	}
}

func recordRayReviewFault(identity model.WorkloadIdentity, state *kube.SessionState, pod model.PodIdentity) {
	prepareRaySuccessReview(identity, state)
	review := state.RaySuccessReview
	if review == nil {
		return
	}
	// Match immutable native-attempt identity, never node name, fault count or
	// event detection time: delayed logs from an earlier retry stay diagnostic.
	same := pod.RayClusterName != "" && pod.RayClusterName == review.RayClusterName
	if pod.Role == "submitter" {
		same = pod.RaySubmissionID != "" && pod.RaySubmissionID == review.SubmissionID
	}
	if same {
		review.HasFault = true
	}
}
