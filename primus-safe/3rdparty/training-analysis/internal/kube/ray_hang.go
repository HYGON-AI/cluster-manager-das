package kube

import "time"

// A bounded current-attempt decision, committed atomically with its Hang event.
// Readers must reject pending transactions and an EventEpoch above CommittedEpoch.
type RaySubmitterHangState struct {
	Version          int       `json:"version"`
	PodUID           string    `json:"podUid"`
	PodName          string    `json:"podName"`
	ContainerName    string    `json:"containerName"`
	ContainerID      string    `json:"containerId"`
	BatchJobUID      string    `json:"batchJobUid"`
	SubmissionID     string    `json:"submissionId"`
	RayClusterName   string    `json:"rayClusterName"`
	NativeRetries    int64     `json:"nativeRetries"`
	ThresholdSeconds int64     `json:"thresholdSeconds"`
	Since            time.Time `json:"since"`
	LastLogAt        time.Time `json:"lastLogAt"`
	CheckedAt        time.Time `json:"checkedAt"`
	EventEpoch       int64     `json:"eventEpoch,omitempty"`
}
