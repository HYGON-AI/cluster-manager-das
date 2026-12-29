/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package v1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type TensorBoardSessionPhase string

const (
	TensorBoardSessionIdle               TensorBoardSessionPhase = "Idle"
	TensorBoardSessionWaitingForDispatch TensorBoardSessionPhase = "WaitingForDispatch"
	TensorBoardSessionStarting           TensorBoardSessionPhase = "Starting"
	TensorBoardSessionReady              TensorBoardSessionPhase = "Ready"
	TensorBoardSessionUnavailable        TensorBoardSessionPhase = "Unavailable"
	TensorBoardSessionRevoking           TensorBoardSessionPhase = "Revoking"
	TensorBoardSessionStopped            TensorBoardSessionPhase = "Stopped"
	// Expired and CleanupPending are retained only so old objects remain readable.
	TensorBoardSessionExpired        TensorBoardSessionPhase = "Expired"
	TensorBoardSessionCleanupPending TensorBoardSessionPhase = "CleanupPending"
)

// TensorBoardStorageSpec is an immutable snapshot of the one persistent
// workspace volume that contains the requested log directory.
type TensorBoardStorageSpec struct {
	VolumeName  string              `json:"volumeName"`
	Type        WorkspaceVolumeType `json:"type,omitempty"`
	ClaimName   string              `json:"claimName,omitempty"`
	HostPath    string              `json:"hostPath,omitempty"`
	MountPath   string              `json:"mountPath"`
	SubPath     string              `json:"subPath,omitempty"`
	Fingerprint string              `json:"fingerprint"`
}

type TensorBoardSessionSpec struct {
	WorkloadID       string                 `json:"workloadId"`
	WorkloadUID      string                 `json:"workloadUID"`
	OwnerUserID      string                 `json:"ownerUserId"`
	ClusterID        string                 `json:"clusterId"`
	Workspace        string                 `json:"workspace"`
	Image            string                 `json:"image"`
	LogDir           string                 `json:"logDir"`
	PathPrefix       string                 `json:"pathPrefix"`
	Storage          TensorBoardStorageSpec `json:"storage"`
	ImagePullSecrets []string               `json:"imagePullSecrets,omitempty"`
	EndTime          *metav1.Time           `json:"endTime,omitempty"`
	ExpiresAt        *metav1.Time           `json:"expiresAt,omitempty"`
	DeleteNow        bool                   `json:"deleteNow,omitempty"`
}

type TensorBoardSessionStatus struct {
	Phase                TensorBoardSessionPhase `json:"phase,omitempty"`
	Message              string                  `json:"message,omitempty"`
	ObservedGeneration   int64                   `json:"observedGeneration,omitempty"`
	DeploymentUID        string                  `json:"deploymentUID,omitempty"`
	ServiceUID           string                  `json:"serviceUID,omitempty"`
	NetworkPolicyUID     string                  `json:"networkPolicyUID,omitempty"`
	UsePythonModule      bool                    `json:"usePythonModule,omitempty"`
	RevocationGeneration int64                   `json:"revocationGeneration,omitempty"`
	CleanupCompleteTime  *metav1.Time            `json:"cleanupCompleteTime,omitempty"`
	LastReconcileTime    *metav1.Time            `json:"lastReconcileTime,omitempty"`
}

// +genclient
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=tbs
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Workload",type=string,JSONPath=`.spec.workloadId`
type TensorBoardSession struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TensorBoardSessionSpec   `json:"spec,omitempty"`
	Status TensorBoardSessionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type TensorBoardSessionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TensorBoardSession `json:"items"`
}

func init() {
	SchemeBuilder.Register(&TensorBoardSession{}, &TensorBoardSessionList{})
}
