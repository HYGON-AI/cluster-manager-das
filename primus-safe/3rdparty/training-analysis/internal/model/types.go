package model

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const ProtocolVersion = "training-analysis/v4"

const (
	MaxObjectBytes      = 256 * 1024
	DefaultPodsPerShard = 200
	MaxEventSamples     = 10
	MaxNodeSamples      = 5
)

type WorkloadIdentity struct {
	Namespace          string
	JobName            string
	PyTorchJobUID      string // holds the underlying job UID regardless of JobKind
	JobKind            string // "RayJob" or "" / "PyTorchJob"
	SubmissionMode     string // RayJob spec.submissionMode, e.g. "K8sJobMode"
	RayJobBackoffLimit int    // number of outer RayJob retries
	RaySubmissionID    string
	RayClusterName     string
	RayNativeRetries   int64
	RayRunning         bool
	WorkloadID         string
	WorkloadUID        string
	Dispatch           string
	DispatchStart      time.Time
	Terminal           bool
	TerminalAt         *time.Time
	Orphan             bool
	CleanupGeneration  string
	MainContainers     map[string]string
	Pods               []PodIdentity
}

type PodIdentity struct {
	RayClusterName       string     `json:"rayClusterName,omitempty"`
	RaySubmissionID      string     `json:"raySubmissionId,omitempty"`
	Name                 string     `json:"name"`
	UID                  string     `json:"uid"`
	Node                 string     `json:"node,omitempty"`
	Role                 string     `json:"role"`
	ReplicaIndex         int        `json:"replicaIndex"`
	ContainerName        string     `json:"containerName"`
	ContainerID          string     `json:"containerId"`
	RestartCount         int32      `json:"restartCount,omitempty"`
	Ready                bool       `json:"ready,omitempty"`
	ReadySince           time.Time  `json:"readySince,omitempty"`
	FirstObserved        time.Time  `json:"firstObserved"`
	CreatedAt            time.Time  `json:"createdAt,omitempty"`
	PodPhase             string     `json:"podPhase,omitempty"`
	TerminatedAt         *time.Time `json:"terminatedAt,omitempty"`
	BatchJobUID          string     `json:"batchJobUid,omitempty"`
	BatchJobBackoffLimit int        `json:"batchJobBackoffLimit,omitempty"`
}

func (w WorkloadIdentity) HangTargets() map[string]struct{} {
	targets := map[string]struct{}{}
	maxWorker := -1
	workerName := ""
	for _, pod := range w.Pods {
		if pod.Role == "master" && pod.ReplicaIndex == 0 {
			targets[pod.Name] = struct{}{}
		}
		if pod.Role == "worker" && pod.ReplicaIndex > maxWorker {
			maxWorker = pod.ReplicaIndex
			workerName = pod.Name
		}
	}
	if workerName != "" {
		targets[workerName] = struct{}{}
	}
	return targets
}

func (w WorkloadIdentity) MetricTargets() map[string]struct{} {
	if w.JobKind == "RayJob" && w.SubmissionMode == "K8sJobMode" {
		targets := map[string]struct{}{}
		for _, pod := range w.Pods {
			if pod.Role == "submitter" {
				targets[pod.Name] = struct{}{}
			}
		}
		return targets
	}
	return w.HangTargets()
}

type PartitionIdentity struct {
	Index        string `json:"index"`
	IndexUUID    string `json:"indexUuid"`
	PrimaryShard int    `json:"primaryShard"`
}

func (p PartitionIdentity) Key() string {
	return p.IndexUUID + "/" + strconv.Itoa(p.PrimaryShard)
}

type PartitionCursor struct {
	Partition         PartitionIdentity `json:"partition"`
	PrimaryTerm       int64             `json:"primaryTerm"`
	CommittedSeqNo    int64             `json:"committedSeqNo"`
	CapturedHead      int64             `json:"capturedHead"`
	RefreshGeneration int64             `json:"refreshGeneration"`
	FirstDiscovered   time.Time         `json:"firstDiscovered"`
	LastDiscovered    time.Time         `json:"lastDiscovered"`
	Retired           bool              `json:"retired,omitempty"`
}

type SourceCapabilities struct {
	SeqNoCursor      bool     `json:"seqNoCursor"`
	PrimaryRouting   bool     `json:"primaryRouting"`
	StableSnapshot   bool     `json:"stableSnapshot"`
	IdentityFields   bool     `json:"identityFields"`
	MultilineOrder   bool     `json:"multilineOrder"`
	SourceOrderField string   `json:"sourceOrderField,omitempty"`
	Missing          []string `json:"missing,omitempty"`
}

func (c SourceCapabilities) CursorReady() bool {
	return c.SeqNoCursor && c.PrimaryRouting && c.StableSnapshot && c.IdentityFields
}

type LogRecord struct {
	EvidenceID   string    `json:"evidenceId"`
	Index        string    `json:"index"`
	IndexUUID    string    `json:"indexUuid"`
	PrimaryShard int       `json:"primaryShard"`
	SeqNo        int64     `json:"seqNo"`
	PrimaryTerm  int64     `json:"primaryTerm"`
	DocumentID   string    `json:"documentId"`
	EventTime    time.Time `json:"eventTime"`
	SourceOrder  string    `json:"sourceOrder,omitempty"`
	Message      string    `json:"message"`
	Stream       string    `json:"stream,omitempty"`
	Pod          string    `json:"pod"`
	PodUID       string    `json:"podUid,omitempty"`
	Container    string    `json:"container"`
	ContainerID  string    `json:"containerId,omitempty"`
	Node         string    `json:"node,omitempty"`
	Role         string    `json:"role"`
	ReplicaIndex int       `json:"replicaIndex"`
}

func (r LogRecord) StreamKey() string {
	return strings.Join([]string{r.PodUID, r.ContainerID, r.Stream}, "\x1f")
}

type Observation struct {
	MetricContext
	EvidenceID   string             `json:"evidenceId"`
	Rule         string             `json:"rule"`
	Category     string             `json:"category"`
	Severity     string             `json:"severity"`
	EventTime    time.Time          `json:"eventTime"`
	Message      string             `json:"message"`
	Pod          string             `json:"pod"`
	PodUID       string             `json:"podUid,omitempty"`
	ContainerID  string             `json:"containerId,omitempty"`
	Node         string             `json:"node,omitempty"`
	Role         string             `json:"role,omitempty"`
	ReplicaIndex int                `json:"replicaIndex,omitempty"`
	Rank         *int               `json:"rank,omitempty"`
	Metrics      map[string]float64 `json:"metrics,omitempty"`
	Recovery     bool               `json:"recovery,omitempty"`
	Locator      LogLocator         `json:"locator,omitempty"`
	PodRef       *PodSlotRef        `json:"podRef,omitempty"`
}

type LogLocator struct {
	Index        string `json:"index,omitempty"`
	IndexUUID    string `json:"indexUuid,omitempty"`
	PrimaryShard int    `json:"primaryShard,omitempty"`
	SeqNo        int64  `json:"seqNo,omitempty"`
	DocumentID   string `json:"documentId,omitempty"`
}

type PodSlotRef struct {
	ShardName         string `json:"shardName"`
	ShardUID          string `json:"shardUid"`
	MappingUID        string `json:"mappingUid"`
	MappingGeneration int64  `json:"mappingGeneration"`
	Slot              int    `json:"slot"`
}

type SourcePage struct {
	Partition         PartitionIdentity  `json:"partition"`
	PrimaryTerm       int64              `json:"primaryTerm"`
	Head              int64              `json:"head"`
	RefreshGeneration int64              `json:"refreshGeneration"`
	Records           []LogRecord        `json:"records"`
	MultilineReady    bool               `json:"multilineReady"`
	Completeness      SearchCompleteness `json:"completeness"`
	NextCursor        int64              `json:"nextCursor"`
	Done              bool               `json:"done"`
}

type SourceSummary struct {
	Capabilities       SourceCapabilities `json:"capabilities"`
	Partitions         int                `json:"partitions"`
	Pages              int                `json:"pages"`
	Records            int                `json:"records"`
	Bytes              int64              `json:"bytes"`
	Backlog            bool               `json:"backlog,omitempty"`
	AllPartitionsEmpty bool               `json:"allPartitionsEmpty,omitempty"`
	LastPartitionKey   string             `json:"lastPartitionKey,omitempty"`
}

type SearchCompleteness struct {
	Complete          bool           `json:"complete"`
	EligibleDocuments int            `json:"eligibleDocuments"`
	AcceptedDocuments int            `json:"acceptedDocuments"`
	ForeignIgnored    int            `json:"foreignIgnored"`
	Rejected          map[string]int `json:"rejected,omitempty"`
}

// TraceFrameState is the compact, Go-owned representation of a multiline
// traceback. Raw traceback line arrays are deliberately not persisted in CRDs.
type TraceFrameState struct {
	State              string     `json:"state"`
	IndexUUID          string     `json:"indexUuid"`
	PrimaryShard       int        `json:"primaryShard"`
	Pod                string     `json:"pod"`
	PodUID             string     `json:"podUid"`
	ContainerID        string     `json:"containerId"`
	Stream             string     `json:"stream,omitempty"`
	Rank               *int       `json:"rank,omitempty"`
	Node               string     `json:"node,omitempty"`
	Role               string     `json:"role,omitempty"`
	ReplicaIndex       int        `json:"replicaIndex,omitempty"`
	Start              LogLocator `json:"start"`
	Last               LogLocator `json:"last"`
	StartedAt          time.Time  `json:"startedAt"`
	LastEventTime      time.Time  `json:"lastEventTime"`
	LastEvidenceID     string     `json:"lastEvidenceId"`
	LineCount          int        `json:"lineCount"`
	ByteCount          int        `json:"byteCount"`
	ExceptionType      string     `json:"exceptionType,omitempty"`
	Summary            string     `json:"summary,omitempty"`
	TerminalEvidenceID string     `json:"terminalEvidenceId,omitempty"`
	Emitted            bool       `json:"emitted,omitempty"`
	Finalized          bool       `json:"finalized,omitempty"`
}

type ParserState map[string]TraceFrameState

type ParserResult struct {
	Observations []Observation `json:"observations"`
	NextState    ParserState   `json:"nextState,omitempty"`
}

type MetricSnapshot struct {
	MetricContext
	ContainerID string             `json:"containerId,omitempty"`
	AttemptUID  string             `json:"attemptUid,omitempty"`
	Pod         string             `json:"pod"`
	PodUID      string             `json:"podUid"`
	Node        string             `json:"node,omitempty"`
	Role        string             `json:"role"`
	EventTime   time.Time          `json:"eventTime"`
	EvidenceID  string             `json:"evidenceId"`
	Values      map[string]float64 `json:"values"`
}

// MetricContext keeps native values separate from framework/source routing.
// Optional fields preserve compatibility with existing Slime/Megatron snapshots.
type MetricContext struct {
	Framework      string `json:"framework,omitempty"`
	MetricKind     string `json:"metricKind,omitempty"`
	Component      string `json:"component,omitempty"`
	Process        string `json:"process,omitempty"`
	Operation      string `json:"operation,omitempty"`
	CheckpointPath string `json:"checkpointPath,omitempty"`
}

type CheckpointSnapshot struct {
	Pod        string    `json:"pod"`
	PodUID     string    `json:"podUid"`
	Node       string    `json:"node,omitempty"`
	EventTime  time.Time `json:"eventTime"`
	EvidenceID string    `json:"evidenceId"`
	Message    string    `json:"message"`
}

type EventSample struct {
	EvidenceID string     `json:"evidenceId"`
	EventTime  time.Time  `json:"eventTime"`
	Message    string     `json:"message"`
	Pod        string     `json:"pod"`
	PodUID     string     `json:"podUid"`
	Node       string     `json:"node,omitempty"`
	Role       string     `json:"role,omitempty"`
	Rank       *int       `json:"rank,omitempty"`
	Locator    LogLocator `json:"locator"`
}

type ShardBitmap struct {
	ShardName         string `json:"shardName"`
	ShardUID          string `json:"shardUid"`
	MappingUID        string `json:"mappingUid"`
	MappingGeneration int64  `json:"mappingGeneration"`
	Bitmap            string `json:"bitmap"`
}

type EventPayload struct {
	Epoch             int64         `json:"epoch"`
	Rule              string        `json:"rule"`
	Category          string        `json:"category"`
	Severity          string        `json:"severity"`
	FirstSeen         time.Time     `json:"firstSeen"`
	LastSeen          time.Time     `json:"lastSeen"`
	DetectedAt        time.Time     `json:"detectedAt"`
	LastDetectedAt    time.Time     `json:"lastDetectedAt"`
	Occurrences       int64         `json:"occurrences"`
	AffectedPodCount  int           `json:"affectedPodCount"`
	AffectedNodeCount int           `json:"affectedNodeCount"`
	MasterCount       int           `json:"masterCount"`
	WorkerCount       int           `json:"workerCount"`
	RankCount         int           `json:"rankCount"`
	PodBitmaps        []ShardBitmap `json:"podBitmaps"`
	Samples           []EventSample `json:"samples"`
	Open              bool          `json:"open"`
	SupersededBy      string        `json:"supersededBy,omitempty"`
	ExecutedActions   []string      `json:"executedActions,omitempty"`
	SuggestedActions  []string      `json:"suggestedActions,omitempty"`
}

func SortSamples(values []EventSample) {
	sort.Slice(values, func(i, j int) bool {
		if values[i].EvidenceID == values[j].EvidenceID {
			return values[i].PodUID < values[j].PodUID
		}
		return values[i].EvidenceID < values[j].EvidenceID
	})
}

func ValidateIdentity(identity WorkloadIdentity) error {
	if identity.Namespace == "" || identity.WorkloadID == "" || identity.WorkloadUID == "" || identity.Dispatch == "" || identity.PyTorchJobUID == "" {
		return fmt.Errorf("incomplete workload identity")
	}
	return nil
}
