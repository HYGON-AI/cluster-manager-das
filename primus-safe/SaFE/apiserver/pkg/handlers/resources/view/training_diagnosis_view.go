/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package view

// TrainingDiagnosisResponse is the read-only aggregation used by the training
// detail log page. Source payloads intentionally stay separate so the UI can
// explain correlation instead of concatenating unrelated alarm text.
type TrainingDiagnosisResponse struct {
	GeneratedAt       string                        `json:"generatedAt"`
	HasFault          bool                          `json:"hasFault"`
	AnalysisAvailable bool                          `json:"analysisAvailable"`
	Progress          *TrainingProgressItem         `json:"progress,omitempty"`
	Sources           map[string]DiagnosisSource    `json:"sources"`
	Sessions          []TrainingAnalysisSessionItem `json:"sessions"`
	TrainingEvents    []TrainingAnalysisEventItem   `json:"trainingEvents"`
	NodeFaults        []TrainingNodeFaultItem       `json:"nodeFaults"`
	OperatorEvents    []TrainingOperatorEventItem   `json:"operatorEvents"`
}

// TrainingProgressItem is the latest parser-produced training progress for the
// newest dispatch. Every metric is optional because training frameworks do not
// necessarily print all fields on each progress line.
type TrainingProgressItem struct {
	EventTime        string   `json:"eventTime"`
	Iteration        *float64 `json:"iteration,omitempty"`
	TotalIterations  *float64 `json:"totalIterations,omitempty"`
	Epoch            *float64 `json:"epoch,omitempty"`
	ConsumedSamples  *float64 `json:"consumedSamples,omitempty"`
	Loss             *float64 `json:"loss,omitempty"`
	GradNorm         *float64 `json:"gradNorm,omitempty"`
	TFlopsPerHCU     *float64 `json:"tflopsPerHCU,omitempty"`
	StepTimeMs       *float64 `json:"stepTimeMs,omitempty"`
	WordsPerSecond   *float64 `json:"wordsPerSecond,omitempty"`
	UpdatesPerSecond *float64 `json:"updatesPerSecond,omitempty"`
	LearningRate     *float64 `json:"learningRate,omitempty"`
}

type DiagnosisSource struct {
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"`
}

type TrainingAnalysisSessionItem struct {
	Name               string `json:"name"`
	Dispatch           string `json:"dispatch"`
	Phase              string `json:"phase"`
	PyTorchJobName     string `json:"pytorchJobName"`
	PyTorchJobUID      string `json:"pytorchJobUID"`
	DispatchStart      string `json:"dispatchStart"`
	CommittedUntil     string `json:"committedUntil,omitempty"`
	LastSuccessfulPoll string `json:"lastSuccessfulPoll,omitempty"`
	LastSourceError    string `json:"lastSourceError,omitempty"`
	ExpectedPods       int64  `json:"expectedPods"`
	ObservedPods       int    `json:"observedPods"`
	CommittedEpoch     int64  `json:"committedEpoch"`
	SnapshotRevision   int64  `json:"snapshotRevision"`
}

type TrainingAnalysisEventItem struct {
	ID                string                        `json:"id"`
	SessionRef        string                        `json:"sessionRef"`
	Dispatch          string                        `json:"dispatch"`
	PyTorchJobName    string                        `json:"pytorchJobName"`
	PyTorchJobUID     string                        `json:"pytorchJobUID"`
	Rule              string                        `json:"rule"`
	Category          string                        `json:"category"`
	Severity          string                        `json:"severity"`
	Message           string                        `json:"message"`
	Pod               string                        `json:"pod,omitempty"`
	Node              string                        `json:"node,omitempty"`
	Role              string                        `json:"role,omitempty"`
	Rank              *int64                        `json:"rank,omitempty"`
	FirstSeen         string                        `json:"firstSeen"`
	LastSeen          string                        `json:"lastSeen"`
	DetectedAt        string                        `json:"detectedAt"`
	LastDetectedAt    string                        `json:"lastDetectedAt"`
	Occurrences       int64                         `json:"occurrences"`
	Overflow          bool                          `json:"overflow"`
	ExecutedActions   []string                      `json:"executedActions"`
	SuggestedActions  []string                      `json:"suggestedActions"`
	AffectedPodCount  int                           `json:"affectedPodCount"`
	AffectedNodeCount int                           `json:"affectedNodeCount"`
	MasterCount       int                           `json:"masterCount"`
	WorkerCount       int                           `json:"workerCount"`
	RankCount         int                           `json:"rankCount"`
	NodeSamples       []string                      `json:"nodeSamples"`
	Samples           []TrainingAnalysisEventSample `json:"samples"`
	Open              bool                          `json:"open"`
	SupersededBy      string                        `json:"supersededBy,omitempty"`
}

type TrainingAnalysisEventSample struct {
	EvidenceID string `json:"evidenceId"`
	EventTime  string `json:"eventTime"`
	Message    string `json:"message"`
	Pod        string `json:"pod"`
	PodUID     string `json:"podUid"`
	Node       string `json:"node,omitempty"`
	Role       string `json:"role,omitempty"`
	Rank       *int64 `json:"rank,omitempty"`
}

type TrainingNodeFaultItem struct {
	ID           string `json:"id"`
	NodeID       string `json:"nodeId"`
	MonitorID    string `json:"monitorId"`
	Message      string `json:"message"`
	Action       string `json:"action"`
	Phase        string `json:"phase"`
	ClusterID    string `json:"clusterId"`
	CreationTime string `json:"creationTime"`
	DeletionTime string `json:"deletionTime,omitempty"`
	Open         bool   `json:"open"`
}

type TrainingOperatorEventItem struct {
	ID                 string `json:"id"`
	Type               string `json:"type"`
	Reason             string `json:"reason"`
	Message            string `json:"message"`
	Severity           string `json:"severity"`
	LastTransitionTime string `json:"lastTransitionTime"`
}
