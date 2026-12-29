package logsource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"training-analysis/internal/model"
)

type PageSink func(context.Context, model.SourcePage) error

type RobustSource struct {
	endpoint         string
	indexPrefix      string
	pageSize         int
	maxDocumentBytes int
	maxResponseBytes int64
	scrollTTL        time.Duration
	maxPages         int
	httpClient       *http.Client
}

func NewRobust(endpoint, indexPrefix string, pageSize, maxDocumentBytes int, maxResponseBytes int64, scrollTTL time.Duration) *RobustSource {
	return &RobustSource{
		endpoint: endpoint, indexPrefix: indexPrefix, pageSize: pageSize,
		maxDocumentBytes: maxDocumentBytes, maxResponseBytes: maxResponseBytes,
		scrollTTL: scrollTTL, maxPages: 8,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

type rawRequest struct {
	URI    string          `json:"uri"`
	Method string          `json:"method"`
	Body   json.RawMessage `json:"body"`
}

type rawEnvelope struct {
	Meta struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"meta"`
	Data struct {
		StatusCode int             `json:"status_code"`
		Body       json.RawMessage `json:"body"`
	} `json:"data"`
}

type searchResponse struct {
	TimedOut bool `json:"timed_out"`
	Shards   struct {
		Failed int `json:"failed"`
	} `json:"_shards"`
	ScrollID string `json:"_scroll_id"`
	Hits     struct {
		Hits []hit `json:"hits"`
	} `json:"hits"`
}

type hit struct {
	Index       string          `json:"_index"`
	ID          string          `json:"_id"`
	SeqNo       int64           `json:"_seq_no"`
	PrimaryTerm int64           `json:"_primary_term"`
	Source      json.RawMessage `json:"_source"`
}

type sourceDocument struct {
	Timestamp string `json:"@timestamp"`
	Message   string `json:"message"`
	Log       string `json:"log"`
	Stream    string `json:"stream"`
	Event     struct {
		Sequence any `json:"sequence"`
	} `json:"event"`
	LogProcessed struct {
		Log    string `json:"log"`
		Stream string `json:"stream"`
		Time   string `json:"time"`
	} `json:"log_processed"`
	Kubernetes struct {
		PodName       string            `json:"pod_name"`
		PodID         string            `json:"pod_id"`
		Host          string            `json:"host"`
		ContainerName string            `json:"container_name"`
		DockerID      string            `json:"docker_id"`
		Labels        map[string]string `json:"labels"`
	} `json:"kubernetes"`
}

type indexSetting struct {
	Settings map[string]string `json:"settings"`
}

type shardStats struct {
	Routing struct {
		Primary bool `json:"primary"`
	} `json:"routing"`
	Refresh struct {
		Total int64 `json:"total"`
	} `json:"refresh"`
	SeqNo struct {
		MaxSeqNo        int64  `json:"max_seq_no"`
		LocalCheckpoint *int64 `json:"local_checkpoint"`
	} `json:"seq_no"`
	RetentionLeases struct {
		PrimaryTerm int64 `json:"primary_term"`
	} `json:"retention_leases"`
}

type statsResponse struct {
	Indices map[string]struct {
		UUID   string                  `json:"uuid"`
		Shards map[string][]shardStats `json:"shards"`
	} `json:"indices"`
}

type partitionHead struct {
	Identity        model.PartitionIdentity
	Term            int64
	Head            int64
	RefreshGen      int64
	LocalCheckpoint *int64
}

func (s *RobustSource) Consume(ctx context.Context, identity model.WorkloadIdentity, cursors map[string]model.PartitionCursor, sink PageSink) (model.SourceSummary, error) {
	result := model.SourceSummary{AllPartitionsEmpty: true}
	partitions, capabilities, err := s.discover(ctx, identity, identity.DispatchStart, time.Now().UTC())
	result.Capabilities = capabilities
	if err != nil {
		return result, err
	}
	if !capabilities.CursorReady() {
		return result, fmt.Errorf("SourceIncompatible: missing capabilities: %s", strings.Join(capabilities.Missing, ","))
	}
	if err := verifyPartitionLedger(partitions, cursors); err != nil {
		return result, err
	}
	result.Partitions = len(partitions)
	for _, partition := range partitions {
		result.LastPartitionKey = partition.Key()
		cursor := int64(-1)
		if committed, ok := cursors[partition.Key()]; ok {
			cursor = committed.CommittedSeqNo
		}
		head, err := s.captureHead(ctx, partition)
		if err != nil {
			return result, err
		}
		if head.Head <= cursor {
			continue
		}
		pages, records, bytesRead, backlog, err := s.readPartition(ctx, identity, head, cursor, capabilities.MultilineOrder, sink)
		result.Pages += pages
		result.Records += records
		result.Bytes += bytesRead
		if pages > 0 {
			result.AllPartitionsEmpty = false
		}
		result.Backlog = result.Backlog || backlog
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func verifyPartitionLedger(discovered []model.PartitionIdentity, cursors map[string]model.PartitionCursor) error {
	byIndex := map[string]string{}
	for _, partition := range discovered {
		byIndex[partition.Index] = partition.IndexUUID
	}
	for _, cursor := range cursors {
		if cursor.Retired {
			continue
		}
		if uuid, found := byIndex[cursor.Partition.Index]; !found || uuid != cursor.Partition.IndexUUID {
			return fmt.Errorf("SourceDataLost: non-retired partition disappeared or changed UUID: %s", cursor.Partition.Key())
		}
	}
	return nil
}

func (s *RobustSource) discover(ctx context.Context, identity model.WorkloadIdentity, since, until time.Time) ([]model.PartitionIdentity, model.SourceCapabilities, error) {
	capabilities := model.SourceCapabilities{SeqNoCursor: true, PrimaryRouting: true, StableSnapshot: true, MultilineOrder: true, SourceOrderField: "_seq_no"}
	indices := s.indices(since, until)
	uri := fmt.Sprintf("/%s/_settings?flat_settings=true&ignore_unavailable=true&allow_no_indices=true", indices)
	body, err := s.raw(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, capabilities, err
	}
	settings := map[string]indexSetting{}
	if err := json.Unmarshal(body, &settings); err != nil {
		return nil, capabilities, fmt.Errorf("decode index settings: %w", err)
	}
	partitions := []model.PartitionIdentity{}
	indexNames := make([]string, 0, len(settings))
	for name := range settings {
		indexNames = append(indexNames, name)
	}
	sort.Strings(indexNames)
	for _, name := range indexNames {
		setting := settings[name].Settings
		uuid := setting["index.uuid"]
		count, err := strconv.Atoi(setting["index.number_of_shards"])
		if uuid == "" || err != nil || count < 1 {
			return nil, capabilities, fmt.Errorf("SourceIncompatible: index %s lacks UUID/shard metadata", name)
		}
		if count != 1 {
			capabilities.MultilineOrder = false
			capabilities.SourceOrderField = ""
		}
		for shard := 0; shard < count; shard++ {
			partitions = append(partitions, model.PartitionIdentity{Index: name, IndexUUID: uuid, PrimaryShard: shard})
		}
	}
	if len(indexNames) == 0 {
		capabilities.IdentityFields = true
		capabilities.MultilineOrder = false
		capabilities.Missing = append(capabilities.Missing, "immutable per-stream line ordinal")
		return partitions, capabilities, nil
	}
	mapping, err := s.raw(ctx, http.MethodGet, "/"+strings.Join(indexNames, ",")+"/_mapping", nil)
	if err != nil {
		return nil, capabilities, err
	}
	mappingText := string(mapping)
	// Only fields used by the server-side filter are capability requirements.
	// Pod/container/node identity is still validated for every returned document;
	// malformed documents are quarantined instead of disabling the whole source.
	required := requiredIndexFields(identity)
	capabilities.IdentityFields = true
	for _, field := range required {
		if !strings.Contains(mappingText, `"`+field+`"`) {
			capabilities.IdentityFields = false
			capabilities.Missing = append(capabilities.Missing, field)
		}
	}
	if !capabilities.MultilineOrder {
		capabilities.Missing = append(capabilities.Missing, "single primary shard required for _seq_no multiline order")
	}
	return partitions, capabilities, nil
}

func (s *RobustSource) captureHead(ctx context.Context, partition model.PartitionIdentity) (partitionHead, error) {
	body, err := s.raw(ctx, http.MethodGet, "/"+partition.Index+"/_stats/refresh?level=shards", nil)
	if err != nil {
		return partitionHead{}, err
	}
	var response statsResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return partitionHead{}, fmt.Errorf("decode shard stats: %w", err)
	}
	index, ok := response.Indices[partition.Index]
	if !ok || index.UUID != partition.IndexUUID {
		return partitionHead{}, fmt.Errorf("partition UUID changed: %s", partition.Key())
	}
	for _, shard := range index.Shards[strconv.Itoa(partition.PrimaryShard)] {
		if shard.Routing.Primary {
			return partitionHead{Identity: partition, Term: shard.RetentionLeases.PrimaryTerm, Head: shard.SeqNo.MaxSeqNo, RefreshGen: shard.Refresh.Total, LocalCheckpoint: shard.SeqNo.LocalCheckpoint}, nil
		}
	}
	return partitionHead{}, fmt.Errorf("primary shard not found: %s", partition.Key())
}

func (s *RobustSource) readPartition(ctx context.Context, identity model.WorkloadIdentity, head partitionHead, cursor int64, multilineReady bool, sink PageSink) (int, int, int64, bool, error) {
	return s.readPartitionForPod(ctx, identity, head, cursor, multilineReady, "", sink)
}

// ConsumePodBackfill replays only one already verified submitter Pod up to the
// partition cursor captured before it was discovered. The caller commits each
// page and its separate backfill cursor through sink; the normal partition
// cursor must not be rewound because replaying other Pods duplicates events.
// done is true only after the bounded search is exhausted. Before the first
// page, the primary local checkpoint must cover the fixed upper sequence and
// a refresh must make that entire prefix searchable.
func (s *RobustSource) ConsumePodBackfill(ctx context.Context, identity model.WorkloadIdentity, partition model.PartitionIdentity, podUID string, cursor, upper int64, sink PageSink) (done bool, err error) {
	if identity.JobKind != "RayJob" || podUID == "" || partition.Index == "" || partition.IndexUUID == "" {
		return false, fmt.Errorf("invalid RayJob submitter backfill identity")
	}
	known := false
	for _, pod := range identity.Pods {
		if pod.UID == podUID && pod.Role == "submitter" && pod.ContainerName != "" && pod.ContainerID != "" {
			known = true
			break
		}
	}
	if !known {
		return false, fmt.Errorf("submitter Pod UID %s lacks complete verified identity", podUID)
	}
	if upper <= cursor {
		return true, nil
	}
	head, err := s.captureHead(ctx, partition)
	if err != nil {
		return false, err
	}
	if head.Head < upper {
		return false, fmt.Errorf("SourceDataLost: partition %s head %d is below backfill bound %d", partition.Key(), head.Head, upper)
	}
	if cursor == -1 {
		if head.LocalCheckpoint == nil {
			return false, fmt.Errorf("SourceIncompatible: partition %s lacks primary local checkpoint", partition.Key())
		}
		if *head.LocalCheckpoint < upper {
			return false, nil
		}
		refreshBody, err := s.raw(ctx, http.MethodPost, "/"+partition.Index+"/_refresh", nil)
		if err != nil {
			return false, fmt.Errorf("refresh backfill partition %s: %w", partition.Key(), err)
		}
		var refresh struct {
			Shards struct {
				Failed *int `json:"failed"`
			} `json:"_shards"`
		}
		if err := json.Unmarshal(refreshBody, &refresh); err != nil || refresh.Shards.Failed == nil || *refresh.Shards.Failed != 0 {
			return false, fmt.Errorf("refresh backfill partition %s failed: %s", partition.Key(), refreshBody)
		}
		// Capture the post-refresh primary term and refresh generation used by
		// the page transaction. Repeating a refresh after an interrupted first
		// page is safe; later pages resume from their committed backfill cursor.
		head, err = s.captureHead(ctx, partition)
		if err != nil {
			return false, err
		}
	}
	mapping, err := s.raw(ctx, http.MethodGet, "/"+partition.Index+"/_mapping", nil)
	if err != nil {
		return false, err
	}
	if !hasPodUIDKeyword(mapping, partition.Index) {
		return false, fmt.Errorf("SourceIncompatible: index %s lacks kubernetes.pod_id.keyword", partition.Index)
	}
	head.Head = upper
	_, _, _, backlog, err := s.readPartitionForPod(ctx, identity, head, cursor, true, podUID, sink)
	return !backlog && err == nil, err
}

func hasPodUIDKeyword(mapping []byte, index string) bool {
	var indices map[string]struct {
		Mappings struct {
			Properties map[string]struct {
				Properties map[string]struct {
					Fields map[string]struct {
						Type string `json:"type"`
					} `json:"fields"`
				} `json:"properties"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	if json.Unmarshal(mapping, &indices) != nil {
		return false
	}
	return indices[index].Mappings.Properties["kubernetes"].Properties["pod_id"].Fields["keyword"].Type == "keyword"
}

func (s *RobustSource) readPartitionForPod(ctx context.Context, identity model.WorkloadIdentity, head partitionHead, cursor int64, multilineReady bool, podUID string, sink PageSink) (int, int, int64, bool, error) {
	body, err := s.initialBodyForPod(identity, cursor, head.Head, podUID)
	if err != nil {
		return 0, 0, 0, false, err
	}
	preference := url.QueryEscape(fmt.Sprintf("_shards:%d|_primary", head.Identity.PrimaryShard))
	uri := fmt.Sprintf("/%s/_search?scroll=%s&preference=%s&allow_partial_search_results=false", head.Identity.Index, s.scrollValue(), preference)
	var scrollID string
	pages, recordCount, lastCursor := 0, 0, cursor
	var byteCount int64
	defer func() {
		if scrollID != "" {
			clearBody, _ := json.Marshal(map[string]any{"scroll_id": []string{scrollID}})
			_, _ = s.raw(context.Background(), http.MethodDelete, "/_search/scroll", clearBody)
		}
	}()
	for {
		responseBody, err := s.raw(ctx, http.MethodPost, uri, body)
		if err != nil {
			return pages, recordCount, byteCount, false, err
		}
		byteCount += int64(len(responseBody))
		var response searchResponse
		if err := json.Unmarshal(responseBody, &response); err != nil {
			return pages, recordCount, byteCount, false, fmt.Errorf("decode OpenSearch page: %w", err)
		}
		if response.TimedOut || response.Shards.Failed != 0 {
			return pages, recordCount, byteCount, false, fmt.Errorf("partial OpenSearch page: timed_out=%t failed_shards=%d", response.TimedOut, response.Shards.Failed)
		}
		scrollID = response.ScrollID
		if len(response.Hits.Hits) == 0 {
			// Empty results never advance to the global shard head. The head also
			// contains unrelated workloads and may be ahead of refresh visibility.
			break
		}
		page := model.SourcePage{Partition: head.Identity, PrimaryTerm: head.Term, Head: head.Head, RefreshGeneration: head.RefreshGen, MultilineReady: multilineReady, Completeness: model.SearchCompleteness{Complete: true, Rejected: map[string]int{}}}
		for _, h := range response.Hits.Hits {
			page.Completeness.EligibleDocuments++
			if h.SeqNo > lastCursor {
				lastCursor = h.SeqNo
			}
			record, decision := s.toRecord(h, identity, head.Identity)
			switch decision {
			case "accepted":
				page.Records = append(page.Records, record)
				page.Completeness.AcceptedDocuments++
			case "foreign", "non-main-container":
				page.Completeness.ForeignIgnored++
			default:
				page.Completeness.Rejected[decision]++
			}
		}
		page.NextCursor = lastCursor
		page.Done = lastCursor >= head.Head
		if err := sink(ctx, page); err != nil {
			return pages, recordCount, byteCount, false, err
		}
		pages++
		recordCount += len(page.Records)
		if page.Done {
			break
		}
		if pages >= s.maxPages {
			return pages, recordCount, byteCount, true, nil
		}
		if scrollID == "" {
			return pages, recordCount, byteCount, false, fmt.Errorf("OpenSearch returned a non-empty page without scroll id")
		}
		body, _ = json.Marshal(map[string]any{"scroll": s.scrollValue(), "scroll_id": scrollID})
		uri = "/_search/scroll"
	}
	return pages, recordCount, byteCount, false, nil
}

func (s *RobustSource) initialBody(identity model.WorkloadIdentity, cursor, head int64) ([]byte, error) {
	return s.initialBodyForPod(identity, cursor, head, "")
}

func (s *RobustSource) initialBodyForPod(identity model.WorkloadIdentity, cursor, head int64, podUID string) ([]byte, error) {
	filters := []any{
		map[string]any{"range": map[string]any{"_seq_no": map[string]int64{"gt": cursor, "lte": head}}},
		map[string]any{"term": map[string]string{"kubernetes.labels.primus-safe_workload_id.keyword": identity.WorkloadID}},
		map[string]any{"term": map[string]string{"kubernetes.labels.primus-safe_workload_dispatch_count.keyword": identity.Dispatch}},
	}
	if podUID != "" {
		filters = append(filters, map[string]any{"term": map[string]string{"kubernetes.pod_id.keyword": podUID}})
	} else if identity.JobKind != "RayJob" {
		filters = append(filters, roleFilterTerms())
	}
	request := map[string]any{
		"_source":             []string{"@timestamp", "message", "log", "stream", "event.sequence", "log_processed.log", "log_processed.stream", "log_processed.time", "kubernetes.pod_name", "kubernetes.pod_id", "kubernetes.host", "kubernetes.container_name", "kubernetes.docker_id", "kubernetes.labels"},
		"query":               map[string]any{"bool": map[string]any{"filter": filters}},
		"sort":                []any{map[string]any{"_seq_no": map[string]string{"order": "asc"}}, map[string]any{"_id": map[string]string{"order": "asc"}}},
		"seq_no_primary_term": true,
		"size":                s.pageSize,
	}
	return json.Marshal(request)
}

func (s *RobustSource) toRecord(h hit, identity model.WorkloadIdentity, partition model.PartitionIdentity) (model.LogRecord, string) {
	if len(h.Source) > s.maxDocumentBytes {
		return model.LogRecord{}, "oversized"
	}
	var doc sourceDocument
	if err := json.Unmarshal(h.Source, &doc); err != nil {
		return model.LogRecord{}, "decode"
	}
	if doc.Kubernetes.Labels["primus-safe_workload_dispatch_count"] != identity.Dispatch {
		return model.LogRecord{}, "dispatch-mismatch"
	}
	docPodUID := strings.TrimSpace(doc.Kubernetes.PodID)
	if docPodUID == "" {
		return model.LogRecord{}, "identity-missing"
	}
	pod, found := podByUID(identity.Pods, docPodUID)
	if !found {
		return model.LogRecord{}, "foreign"
	}
	if pod.Name != doc.Kubernetes.PodName {
		return model.LogRecord{}, "identity-contradiction"
	}
	if !matchesRole(identity, pod.Role, doc.Kubernetes.Labels) {
		return model.LogRecord{}, "role-mismatch"
	}
	if pod.ContainerName == "" || doc.Kubernetes.ContainerName != pod.ContainerName {
		return model.LogRecord{}, "non-main-container"
	}
	docContainerID, containerOK := normalizeContainerID(doc.Kubernetes.DockerID)
	wantContainerID, wantOK := normalizeContainerID(pod.ContainerID)
	if !containerOK || !wantOK {
		return model.LogRecord{}, "identity-missing"
	}
	if docPodUID != pod.UID || docContainerID != wantContainerID {
		if docPodUID != pod.UID && docContainerID != wantContainerID {
			return model.LogRecord{}, "foreign"
		}
		if docPodUID == pod.UID {
			return model.LogRecord{}, "container-epoch-mismatch"
		}
		return model.LogRecord{}, "identity-contradiction"
	}
	eventTime, err := parseEventTime(doc)
	if err != nil || eventTime.Before(identity.DispatchStart) {
		return model.LogRecord{}, "timestamp"
	}
	message, stream := effectiveLog(doc)
	evidence := sha256.Sum256([]byte(identity.WorkloadUID + "\x00" + identity.Dispatch + "\x00" + identity.PyTorchJobUID + "\x00" + partition.IndexUUID + "\x00" + strconv.Itoa(partition.PrimaryShard) + "\x00" + strconv.FormatInt(h.SeqNo, 10) + "\x00" + h.ID))
	return model.LogRecord{
		EvidenceID: hex.EncodeToString(evidence[:]), Index: h.Index, IndexUUID: partition.IndexUUID,
		PrimaryShard: partition.PrimaryShard, SeqNo: h.SeqNo, PrimaryTerm: h.PrimaryTerm,
		DocumentID: h.ID, EventTime: eventTime, SourceOrder: sourceOrder(doc), Message: message, Stream: stream,
		Pod: pod.Name, PodUID: pod.UID, Container: doc.Kubernetes.ContainerName, ContainerID: docContainerID,
		Node: doc.Kubernetes.Host, Role: pod.Role, ReplicaIndex: pod.ReplicaIndex,
	}, "accepted"
}

func parseEventTime(doc sourceDocument) (time.Time, error) {
	value := doc.Timestamp
	if value == "" {
		value = doc.LogProcessed.Time
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return parsed.UTC(), err
}

func sourceOrder(doc sourceDocument) string {
	if doc.Event.Sequence == nil {
		return ""
	}
	return fmt.Sprint(doc.Event.Sequence)
}

func normalizeContainerID(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	if index := strings.Index(value, "://"); index >= 0 {
		value = value[index+3:]
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) < 12 {
		return "", false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return "", false
		}
	}
	return value, true
}

func effectiveLog(doc sourceDocument) (string, string) {
	if doc.Message != "" {
		return doc.Message, doc.Stream
	}
	if doc.LogProcessed.Log != "" {
		return doc.LogProcessed.Log, doc.LogProcessed.Stream
	}
	var nested struct {
		Log    string `json:"log"`
		Stream string `json:"stream"`
	}
	if json.Unmarshal([]byte(doc.Log), &nested) == nil && nested.Log != "" {
		return nested.Log, nested.Stream
	}
	return doc.Log, doc.Stream
}

func podByUID(pods []model.PodIdentity, uid string) (model.PodIdentity, bool) {
	for _, pod := range pods {
		if pod.UID == uid {
			return pod, true
		}
	}
	return model.PodIdentity{}, false
}

func requiredIndexFields(identity model.WorkloadIdentity) []string {
	if identity.JobKind == "RayJob" {
		return []string{"primus-safe_workload_id", "primus-safe_workload_dispatch_count"}
	}
	return []string{"primus-safe_workload_id", "primus-safe_workload_dispatch_count", "training_kubeflow_org/replica-type"}
}

func roleFilterTerms() map[string]any {
	return map[string]any{"terms": map[string]any{"kubernetes.labels.training_kubeflow_org/replica-type.keyword": []string{"master", "worker"}}}
}

// matchesRole checks that the ES document's role label matches the expected pod role.
// For RayJob, "head" maps to role "master"; for PyTorchJob, the replica-type is compared directly.
func matchesRole(identity model.WorkloadIdentity, podRole string, labels map[string]string) bool {
	if identity.JobKind == "RayJob" {
		if strings.EqualFold(podRole, "submitter") {
			// The Kubernetes discovery path has already verified this Pod's
			// ownership. Its immutable UID and main container are checked above.
			return true
		}
		nodeType := strings.ToLower(labels["ray_io/node-type"])
		switch nodeType {
		case "head":
			return strings.EqualFold(podRole, "master")
		case "worker":
			return strings.EqualFold(podRole, "worker")
		}
		return false
	}
	return strings.EqualFold(podRole, labels["training_kubeflow_org/replica-type"])
}

func (s *RobustSource) raw(ctx context.Context, method, uri string, body []byte) ([]byte, error) {
	if body == nil {
		body = []byte(`{}`)
	}
	payload, err := json.Marshal(rawRequest{URI: uri, Method: method, Body: body})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint+"/api/v1/logs/raw", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Robust Analyzer request: %w", err)
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, s.maxResponseBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > s.maxResponseBytes {
		return nil, fmt.Errorf("Robust Analyzer response exceeds %d bytes", s.maxResponseBytes)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Robust Analyzer HTTP %d: %.512s", resp.StatusCode, data)
	}
	var envelope rawEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("decode Robust Analyzer envelope: %w", err)
	}
	if envelope.Meta.Code != 0 && envelope.Meta.Code != 2000 {
		return nil, fmt.Errorf("Robust Analyzer code %d: %s", envelope.Meta.Code, envelope.Meta.Message)
	}
	if envelope.Data.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenSearch HTTP %d: %.512s", envelope.Data.StatusCode, envelope.Data.Body)
	}
	return envelope.Data.Body, nil
}

func (s *RobustSource) indices(since, until time.Time) string {
	day := time.Date(since.UTC().Year(), since.UTC().Month(), since.UTC().Day(), 0, 0, 0, 0, time.UTC)
	last := time.Date(until.UTC().Year(), until.UTC().Month(), until.UTC().Day(), 0, 0, 0, 0, time.UTC)
	values := []string{}
	for !day.After(last) {
		values = append(values, s.indexPrefix+day.Format("2006.01.02"))
		day = day.AddDate(0, 0, 1)
	}
	return strings.Join(values, ",")
}

func (s *RobustSource) scrollValue() string {
	seconds := int64(s.scrollTTL / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return fmt.Sprintf("%ds", seconds)
}
