package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"training-analysis/internal/config"
	"training-analysis/internal/kube"
	"training-analysis/internal/logsource"
	"training-analysis/internal/model"
)

type LogSource interface {
	Consume(context.Context, model.WorkloadIdentity, map[string]model.PartitionCursor, logsource.PageSink) (model.SourceSummary, error)
	ConsumePodBackfill(context.Context, model.WorkloadIdentity, model.PartitionIdentity, string, int64, int64, logsource.PageSink) (bool, error)
}

type Parser interface {
	Resize(context.Context, int) error
	Analyze(context.Context, string, model.ParserState, []model.LogRecord, bool) (model.ParserResult, error)
	WorkerCount() int
}

type KubeStore interface {
	Discover(context.Context) ([]model.WorkloadIdentity, error)
	FindRaySubmitters(context.Context, model.WorkloadIdentity) ([]model.PodIdentity, error)
	ListOpenSessions(context.Context) ([]kube.OpenSession, error)
	LoadOrCreateSession(context.Context, model.WorkloadIdentity) (kube.OpenSession, error)
	EnsurePodShards(context.Context, model.WorkloadIdentity, string, string, int64, int) (map[string]kube.SlotRecord, bool, error)
	LoadSlots(context.Context, string, string, int64) ([]model.PodIdentity, map[string]kube.SlotRecord, error)
	LoadParserState(context.Context, string, string, int64) (model.ParserState, error)
	RefreshSnapshot(context.Context, string, string, kube.SessionState) (kube.SessionState, error)
	SaveSession(context.Context, string, string, kube.SessionState) error
	CommitPage(context.Context, kube.CommitRequest) (kube.SessionState, error)
	CanWrite(context.Context, model.WorkloadIdentity) error
	AcknowledgeCleanup(context.Context, model.WorkloadIdentity, string) error
	GarbageCollect(context.Context, time.Time) error
}

type Controller struct {
	config     config.Config
	kube       KubeStore
	source     LogSource
	parser     Parser
	instanceID string
	now        func() time.Time
}

type workItem struct {
	session    kube.OpenSession
	slots      map[string]kube.SlotRecord
	submitters []model.PodIdentity
}

func New(cfg config.Config, store KubeStore, source LogSource, parser Parser, instanceID string) *Controller {
	return &Controller{config: cfg, kube: store, source: source, parser: parser, instanceID: instanceID, now: func() time.Time { return time.Now().UTC() }}
}

func (c *Controller) Run(ctx context.Context) error {
	ticker := time.NewTicker(c.config.PollInterval)
	defer ticker.Stop()
	for {
		if err := c.Tick(ctx); err != nil {
			log.Printf("reconcile tick: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (c *Controller) Tick(ctx context.Context) error {
	now := c.now().UTC()
	if err := c.kube.GarbageCollect(ctx, now); err != nil {
		log.Printf("analysis GC: %v", err)
	}
	identities, err := c.kube.Discover(ctx)
	if err != nil {
		return fmt.Errorf("discover workloads: %w", err)
	}
	open, err := c.kube.ListOpenSessions(ctx)
	if err != nil {
		return fmt.Errorf("list open Sessions: %w", err)
	}
	items := map[string]workItem{}
	currentByJobUID := map[string]model.WorkloadIdentity{}
	maxExpected := 0
	for _, identity := range identities {
		currentByJobUID[identity.Namespace+"/"+identity.PyTorchJobUID] = identity
		if identity.CleanupGeneration != "" {
			if err := c.kube.AcknowledgeCleanup(ctx, identity, c.instanceID); err != nil {
				log.Printf("cleanup ack %s/%s: %v", identity.Namespace, identity.JobName, err)
			}
			continue
		}
		session, err := c.kube.LoadOrCreateSession(ctx, identity)
		if err != nil {
			log.Printf("prepare %s/%s dispatch=%s: %v", identity.Namespace, identity.JobName, identity.Dispatch, err)
			continue
		}
		var discoveredSubmitters []model.PodIdentity
		if identity.JobKind == "RayJob" && identity.SubmissionMode == "K8sJobMode" && !identity.Terminal {
			discoveredSubmitters, err = c.kube.FindRaySubmitters(ctx, identity)
			if err != nil {
				session.State.Conditions["SubmitterDiscoveryError"] = err.Error()
			} else {
				delete(session.State.Conditions, "SubmitterDiscoveryError")
				identity.Pods = append(identity.Pods, discoveredSubmitters...)
			}
		}
		capacity := podCapacity(maxInt(session.State.ExpectedPods, len(identity.Pods)), c.config.MaxPodIncarnations)
		slots, changed, err := c.kube.EnsurePodShards(ctx, identity, session.Name, session.UID, session.State.CommittedEpoch, capacity)
		if err != nil {
			session.State.Conditions[conditionName(err)] = err.Error()
			_ = c.kube.SaveSession(ctx, identity.Namespace, session.Name, session.State)
			continue
		}
		session.State.ExpectedPods = maxInt(session.State.ExpectedPods, len(identity.Pods))
		session.State.ObservedPods = len(slots)
		if changed {
			session.State, err = c.kube.RefreshSnapshot(ctx, identity.Namespace, session.Name, session.State)
			if err != nil {
				log.Printf("publish shard mapping %s/%s: %v", identity.Namespace, session.Name, err)
				continue
			}
		}
		identity.Pods = identitiesFromSlots(slots)
		if identity.JobKind == "RayJob" && identity.SubmissionMode == "K8sJobMode" && !identity.Terminal {
			if hasCompleteSubmitter(slots) {
				delete(session.State.Conditions, "SubmitterPending")
			} else {
				session.State.Conditions["SubmitterPending"] = "waiting for the KubeRay submitter Job Pod"
			}
		}
		session.Identity = identity
		items[identity.Namespace+"/"+session.Name] = workItem{session: session, slots: slots, submitters: discoveredSubmitters}
		maxExpected = maxInt(maxExpected, session.State.ExpectedPods)
	}
	for _, session := range open {
		key := session.Identity.Namespace + "/" + session.Name
		if _, exists := items[key]; exists {
			continue
		}
		if current, exists := currentByJobUID[session.Identity.Namespace+"/"+session.Identity.PyTorchJobUID]; exists {
			session.Identity.Terminal, session.Identity.TerminalAt, session.Identity.Orphan = current.Terminal, current.TerminalAt, false
		} else {
			session.Identity.Terminal, session.Identity.Orphan = true, true
		}
		pods, slots, err := c.kube.LoadSlots(ctx, session.Identity.Namespace, session.Name, session.State.CommittedEpoch)
		if err != nil {
			log.Printf("load orphan slots %s/%s: %v", session.Identity.Namespace, session.Name, err)
			continue
		}
		session.Identity.Pods = pods
		items[key] = workItem{session: session, slots: slots}
		maxExpected = maxInt(maxExpected, session.State.ExpectedPods)
	}
	desiredWorkers := c.config.ParserWorkers(maxExpected)
	if err := c.parser.Resize(ctx, desiredWorkers); err != nil {
		return err
	}
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	semaphore := make(chan struct{}, 4)
	var wait sync.WaitGroup
	for _, key := range keys {
		item := items[key]
		wait.Add(1)
		go func() {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			reconcileCtx, cancel := context.WithTimeout(ctx, c.config.ReconcileTimeout)
			defer cancel()
			if err := c.reconcile(reconcileCtx, item); err != nil {
				log.Printf("reconcile %s/%s dispatch=%s: %v", item.session.Identity.Namespace, item.session.Identity.JobName, item.session.Identity.Dispatch, err)
			}
		}()
	}
	wait.Wait()
	return nil
}

func (c *Controller) reconcile(ctx context.Context, item workItem) error {
	identity := item.session.Identity
	state := item.session.State
	state.EnsureMaps()
	prepareRaySuccessReview(identity, &state)
	now := c.now().UTC()
	if identity.JobKind == "RayJob" && identity.SubmissionMode == "K8sJobMode" {
		if err := c.syncSubmitterAttempts(&state, identity, item.submitters, identity.Pods, now); err != nil {
			state.Conditions[conditionName(err)] = err.Error()
			_ = c.kube.SaveSession(ctx, identity.Namespace, item.session.Name, state)
			return err
		}
	}
	syncRaySubmitterHang(identity, &state, now)
	waitingForSubmitter := identity.JobKind == "RayJob" && identity.SubmissionMode == "K8sJobMode" && !identity.Orphan && !identity.Terminal && state.CurrentSubmitterAttemptUID == ""
	if state.Phase == "Sealed" {
		return nil
	}
	parserState, err := c.kube.LoadParserState(ctx, identity.Namespace, item.session.Name, state.CommittedEpoch)
	if err != nil {
		return fmt.Errorf("load parser state: %w", err)
	}
	if identity.Terminal || identity.Orphan {
		if state.Phase == "Running" {
			state.Phase = "Draining"
		}
		if identity.Orphan && state.OrphanedAt == nil {
			value := now
			state.OrphanedAt = &value
		}
	}
	if len(identity.Pods) == 0 {
		state.Conditions["IdentityIncomplete"] = "no complete Pod UID/container ID/main container identity was captured"
		if (identity.Terminal || identity.Orphan) && !waitingForSubmitter {
			c.maybeSeal(&state, now, false)
		}
		return c.kube.SaveSession(ctx, identity.Namespace, item.session.Name, state)
	}
	newRecords := 0
	rejectedBefore := rejectedTotal(state)
	backfillPending := false
	if identity.JobKind == "RayJob" {
		for ai := 0; ai < len(state.SubmitterAttempts); ai++ {
			uid := state.SubmitterAttempts[ai].Pod.UID
			if uid == "" || state.SubmitterAttempts[ai].LogCollectionClosed {
				continue
			}
			keys := make([]string, 0, len(state.SubmitterAttempts[ai].Backfill))
			for key := range state.SubmitterAttempts[ai].Backfill {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				backfill := state.SubmitterAttempts[ai].Backfill[key]
				if backfill.Done {
					continue
				}
				state.Conditions["SubmitterBackfillPending"] = "replaying submitter logs within each Pod attempt before resuming the ordinary cursor"
				done, backfillErr := c.source.ConsumePodBackfill(ctx, identity, backfill.Partition, uid, backfill.CommittedSeqNo, backfill.UpperSeqNo, func(pageCtx context.Context, page model.SourcePage) error {
					count, err := c.commitSourcePage(pageCtx, item, &state, &parserState, page, now, uid, key)
					newRecords += count
					return err
				})
				if backfillErr != nil {
					suppressRaySubmitterHang(&state, now)
					state.LastSourceError = backfillErr.Error()
					state.Conditions[conditionName(backfillErr)] = backfillErr.Error()
					_ = c.kube.SaveSession(context.WithoutCancel(ctx), identity.Namespace, item.session.Name, state)
					return backfillErr
				}
				currentIndex := attemptIndex(state.SubmitterAttempts, uid)
				if currentIndex < 0 {
					break
				}
				backfill = state.SubmitterAttempts[currentIndex].Backfill[key]
				if done {
					backfill.Done = true
					state.SubmitterAttempts[currentIndex].Backfill[key] = backfill
				} else {
					backfillPending = true
				}
			}
			currentIndex := attemptIndex(state.SubmitterAttempts, uid)
			if currentIndex >= 0 && len(state.SubmitterAttempts[currentIndex].Backfill) > 0 {
				allDone := true
				for _, cursor := range state.SubmitterAttempts[currentIndex].Backfill {
					allDone = allDone && cursor.Done
				}
				if allDone {
					state.SubmitterAttempts[currentIndex].Backfill = nil
				}
			}
		}
	}
	if backfillPending {
		suppressRaySubmitterHang(&state, now)
		return c.kube.SaveSession(ctx, identity.Namespace, item.session.Name, state)
	}
	delete(state.Conditions, "SubmitterBackfillPending")
	closeExpiredSubmitterAttempts(&state, now)
	summary, sourceErr := c.source.Consume(ctx, identity, state.PartitionCursors, func(pageCtx context.Context, page model.SourcePage) error {
		count, err := c.commitSourcePage(pageCtx, item, &state, &parserState, page, now, "", "")
		newRecords += count
		return err
	})
	if sourceErr != nil {
		suppressRaySubmitterHang(&state, now)
		state.LastSourceError = sourceErr.Error()
		state.Conditions[conditionName(sourceErr)] = sourceErr.Error()
		_ = c.kube.SaveSession(context.WithoutCancel(ctx), identity.Namespace, item.session.Name, state)
		return sourceErr
	}
	state.LastSourceError = ""
	delete(state.Conditions, "SourceIncompatible")
	if summary.Capabilities.MultilineOrder {
		delete(state.Conditions, "MultilineSourceIncompatible")
	} else {
		state.Conditions["MultilineSourceIncompatible"] = "traceback assembly disabled: OpenSearch index has multiple primary shards without Pod routing; single-line header detection remains enabled"
	}
	closeExpiredSubmitterAttempts(&state, now)
	compactClosedSubmitterAttempts(&state)
	if !identity.Terminal && !identity.Orphan {
		state.Phase, state.DrainQuietSince = "Running", nil
		hangs := []model.Observation{}
		if identity.JobKind != "RayJob" || identity.SubmissionMode != "K8sJobMode" {
			hangs = evaluateHang(identity, state, now, c.config.HangThreshold)
		} else {
			hangs = evaluateRaySubmitterHang(identity, &state, summary, rejectedTotal(state) > rejectedBefore, now)
		}
		if len(hangs) != 0 {
			hangBaseline := cloneSessionState(state)
			eligible := hangs[:0]
			for i := range hangs {
				slot, ok := item.slots[hangs[i].PodUID]
				if !ok {
					continue
				}
				hangs[i].PodRef = &slot.Ref
				if hangs[i].Rule != raySubmitterHangRule {
					recordRayReviewFault(identity, &state, slot.Identity)
				} else {
					state.RaySubmitterHang.EventEpoch = state.CommittedEpoch + 1
				}
				state.HangEmitted[hangKey(identity, hangs[i].PodUID, hangs[i].ContainerID)] = true
				eligible = append(eligible, hangs[i])
			}
			if len(eligible) != 0 {
				if err := c.kube.CanWrite(ctx, identity); err != nil {
					return err
				}
				updated, err := c.kube.CommitPage(ctx, kube.CommitRequest{
					Identity: identity, SessionName: item.session.Name, SessionUID: item.session.UID,
					State: hangBaseline, ProposedState: cloneSessionState(state), Page: model.SourcePage{Completeness: model.SearchCompleteness{Complete: true, Rejected: map[string]int{}}},
					Observations: eligible, Slots: item.slots, EpisodeWindow: c.config.EpisodeAdjacency, DetectedAt: now,
				})
				if err != nil {
					return err
				}
				state = updated
			}
		}
	} else {
		state.Phase = "Draining"
		if waitingForSubmitter || hasOpenSubmitterAttempts(state) {
			state.DrainQuietSince = nil
		} else {
			c.maybeSeal(&state, now, newRecords > 0 || summary.Backlog || !summary.AllPartitionsEmpty)
		}
	}
	if state.Phase != "Sealed" {
		if err := c.kube.CanWrite(ctx, identity); err != nil {
			return err
		}
		updated, err := c.kube.CommitPage(ctx, kube.CommitRequest{
			Identity: identity, SessionName: item.session.Name, SessionUID: item.session.UID,
			State: cloneSessionState(state), ProposedState: cloneSessionState(state),
			Page:  model.SourcePage{Completeness: model.SearchCompleteness{Complete: true, Rejected: map[string]int{}}},
			Slots: item.slots, EpisodeWindow: c.config.EpisodeAdjacency, DetectedAt: now, CloseStaleOpen: true,
		})
		if err != nil {
			return err
		}
		state = updated
	}
	if state.RaySuccessReview != nil && state.Phase == "Sealed" && !identity.Orphan &&
		state.LastSourceError == "" && summary.Capabilities.MultilineOrder &&
		!summary.Backlog && summary.AllPartitionsEmpty && state.Pending == nil {
		state.RaySuccessReview.Complete = true
	}
	return c.kube.SaveSession(ctx, identity.Namespace, item.session.Name, state)
}

func hasCompleteSubmitterFromPods(pods []model.PodIdentity) bool {
	return completeSubmitter(pods) != nil
}

func hasCompleteSubmitter(slots map[string]kube.SlotRecord) bool {
	for _, slot := range slots {
		pod := slot.Identity
		if pod.Role == "submitter" && pod.UID != "" && pod.ContainerName != "" && pod.ContainerID != "" {
			return true
		}
	}
	return false
}

func completeSubmitter(pods []model.PodIdentity) *model.PodIdentity {
	for i := range pods {
		pod := &pods[i]
		if pod.Role == "submitter" && pod.UID != "" && pod.ContainerName != "" && pod.ContainerID != "" {
			return pod
		}
	}
	return nil
}

func (c *Controller) commitSourcePage(ctx context.Context, item workItem, state *kube.SessionState, parserState *model.ParserState, page model.SourcePage, now time.Time, backfillAttemptUID, backfillKey string) (int, error) {
	identity := item.session.Identity
	baseline := cloneSessionState(*state)
	proposed := cloneSessionState(*state)
	filteredRecords := make([]model.LogRecord, 0, len(page.Records))
	for _, record := range page.Records {
		if submitterAttemptClosed(proposed, record.PodUID) {
			continue
		}
		if index := attemptIndex(proposed.SubmitterAttempts, record.PodUID); index >= 0 {
			recordSubmitterLogActivity(&proposed, record.PodUID, now)
		}
		proposed.LastActivityAt[record.PodUID] = now
		recordRaySubmitterHangActivity(&proposed, record, now)
		filteredRecords = append(filteredRecords, record)
	}
	page.Records = filteredRecords
	if backfillAttemptUID != "" && backfillKey != "" {
		if index := attemptIndex(proposed.SubmitterAttempts, backfillAttemptUID); index >= 0 {
			cursor := proposed.SubmitterAttempts[index].Backfill[backfillKey]
			cursor.CommittedSeqNo = page.NextCursor
			proposed.SubmitterAttempts[index].Backfill[backfillKey] = cursor
		}
	}
	observations := []model.Observation{}
	nextParserState := *parserState
	if len(page.Records) != 0 {
		parsed, err := c.parser.Analyze(ctx, item.session.UID, *parserState, page.Records, page.MultilineReady)
		if err != nil {
			return 0, fmt.Errorf("parser: %w", err)
		}
		nextParserState = parsed.NextState
		observations = c.consumeParserResults(identity, &proposed, parsed.Observations, item.slots)
	}
	if err := c.kube.CanWrite(ctx, identity); err != nil {
		return 0, err
	}
	updated, err := c.kube.CommitPage(ctx, kube.CommitRequest{
		Identity: identity, SessionName: item.session.Name, SessionUID: item.session.UID,
		State: baseline, ProposedState: proposed, Page: page, NextParserState: nextParserState, Observations: observations, Slots: item.slots,
		EpisodeWindow: c.config.EpisodeAdjacency, DetectedAt: now, AdvanceCursor: backfillAttemptUID == "",
	})
	if err != nil {
		return 0, err
	}
	*state = updated
	*parserState = nextParserState
	return len(page.Records), nil
}

func attemptIndexByUID(attempts []kube.SubmitterAttempt, uid string) int {
	return attemptIndex(attempts, uid)
}

func cloneSessionState(value kube.SessionState) kube.SessionState {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	var result kube.SessionState
	if err := json.Unmarshal(data, &result); err != nil {
		panic(err)
	}
	result.EnsureMaps()
	return result
}

func (c *Controller) consumeParserResults(identity model.WorkloadIdentity, state *kube.SessionState, observations []model.Observation, slots map[string]kube.SlotRecord) []model.Observation {
	faults := []model.Observation{}
	metricTargets := identity.MetricTargets()
	for _, observation := range observations {
		slot, found := slots[observation.PodUID]
		if !found {
			continue
		}
		observation.PodRef = &slot.Ref
		switch observation.Rule {
		case "training-metrics":
			if !isCurrentSubmitterMetric(observation.Role, observation.PodUID, state.CurrentSubmitterAttemptUID) {
				continue
			}
			if _, allowed := metricTargets[observation.Pod]; !allowed {
				continue
			}
			if observation.Framework == "verl" {
				storeVerlMetric(state, observation)
				continue
			}
			key := observation.Role + "-" + strconv.Itoa(observation.ReplicaIndex)
			old, exists := state.Metrics[key]
			newSubmitterAttempt := observation.Role == "submitter" && (!exists || old.AttemptUID != observation.PodUID)
			if newSubmitterAttempt || !exists || observation.EventTime.After(old.EventTime) {
				state.Metrics[key] = model.MetricSnapshot{
					AttemptUID: func() string {
						if observation.Role == "submitter" {
							return observation.PodUID
						}
						return ""
					}(),
					Pod: observation.Pod, PodUID: observation.PodUID, Node: observation.Node,
					Role: observation.Role, EventTime: observation.EventTime,
					EvidenceID: observation.EvidenceID, Values: observation.Metrics,
				}
			}
		case "checkpoint-saved":
			if _, allowed := metricTargets[observation.Pod]; !allowed {
				continue
			}
			if state.Checkpoint == nil || observation.EventTime.After(state.Checkpoint.EventTime) {
				state.Checkpoint = &model.CheckpointSnapshot{
					Pod: observation.Pod, PodUID: observation.PodUID, Node: observation.Node,
					EventTime: observation.EventTime, EvidenceID: observation.EvidenceID, Message: observation.Message,
				}
			}
		default:
			recordRayReviewFault(identity, state, slot.Identity)
			faults = append(faults, observation)
		}
	}
	return faults
}

func (c *Controller) maybeSeal(state *kube.SessionState, now time.Time, changed bool) {
	if changed || state.DrainQuietSince == nil {
		value := now
		state.DrainQuietSince = &value
		return
	}
	if now.Sub(*state.DrainQuietSince) < c.config.DrainSilence {
		return
	}
	state.Phase = "Sealed"
	value := now
	state.SealedAt = &value
	for key, cursor := range state.PartitionCursors {
		cursor.Retired = true
		state.PartitionCursors[key] = cursor
	}
}

func evaluateHang(identity model.WorkloadIdentity, state kube.SessionState, now time.Time, threshold time.Duration) []model.Observation {
	result := []model.Observation{}
	targets := identity.HangTargets()
	for _, pod := range identity.Pods {
		if _, target := targets[pod.Name]; !target || !pod.Ready {
			continue
		}
		base := pod.ReadySince
		if activity, found := state.LastActivityAt[pod.UID]; found && activity.After(base) {
			base = activity
		}
		if base.IsZero() || now.Sub(base) < threshold || state.HangEmitted[hangKey(identity, pod.UID, pod.ContainerID)] {
			continue
		}
		eventTime := base.Add(threshold)
		digest := sha256.Sum256([]byte(SessionNameForEvidence(identity) + "\x00" + pod.UID + "\x00" + pod.ContainerID + "\x00" + base.Format(time.RFC3339Nano)))
		result = append(result, model.Observation{
			EvidenceID: hex.EncodeToString(digest[:]), Rule: "log-hang", Category: "Hang", Severity: "Critical",
			EventTime: eventTime, Message: fmt.Sprintf("no new eligible training log for %s", threshold),
			Pod: pod.Name, PodUID: pod.UID, ContainerID: pod.ContainerID, Node: pod.Node,
			Role: pod.Role, ReplicaIndex: pod.ReplicaIndex,
		})
	}
	return result
}

func hangKey(identity model.WorkloadIdentity, podUID, containerID string) string {
	return identity.Dispatch + "/" + podUID + "/" + containerID
}

func identitiesFromSlots(slots map[string]kube.SlotRecord) []model.PodIdentity {
	result := make([]model.PodIdentity, 0, len(slots))
	for _, slot := range slots {
		result = append(result, slot.Identity)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func podCapacity(expected, hardMax int) int {
	want := maxInt(expected*2, expected+200)
	if want > hardMax {
		return hardMax
	}
	return want
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func conditionName(err error) string {
	text := err.Error()
	if index := strings.IndexByte(text, ':'); index > 0 {
		text = text[:index]
	}
	text = strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, text)
	if text == "" {
		return "ControllerError"
	}
	if len(text) > 64 {
		text = text[:64]
	}
	return text
}

func SessionNameForEvidence(identity model.WorkloadIdentity) string {
	return identity.WorkloadUID + "/" + identity.Dispatch + "/" + identity.PyTorchJobUID
}
