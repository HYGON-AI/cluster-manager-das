package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agenttypes "github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode %s = %04o, want %04o", path, got, want)
	}
}

func TestDurableStateIsReadableButNotWritableByOtherUsers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := store.AcquireLease()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	now := time.Now().UTC()
	if _, err := store.SaveObservationIntent(observation("001", agenttypes.StatusError, now)); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFSM(FSM{SchemaVersion: 1, MonitorID: "001", Generation: "rev", LockToken: "token"}); err != nil {
		t.Fatal(err)
	}
	wal, err := NewWAL(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := wal.Append(NewTransition("node", "001", "rev", "token", true, false, false, "fault", now)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, filepath.Join(dir, "fsm"), filepath.Join(dir, "pending-observation")} {
		requireMode(t, path, 0755)
	}
	for _, path := range []string{
		filepath.Join(dir, "node-agent.lock"),
		filepath.Join(dir, "fsm", "001.json"),
		filepath.Join(dir, "pending-observation", "001.json"),
		filepath.Join(dir, "state-transition.wal"),
	} {
		requireMode(t, path, 0644)
	}
}

func observation(id string, status int, at time.Time) *agenttypes.MonitorMessage {
	return &agenttypes.MonitorMessage{ID: id, StatusCode: status, Generation: "rev", TransitionTime: at}
}

func TestObservationQueueKeepsCurrentAndLatestSuccessor(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	current := observation("001", agenttypes.StatusError, now)
	if enqueue, err := store.SaveObservationIntent(current); err != nil || !enqueue {
		t.Fatalf("store current: enqueue=%t err=%v", enqueue, err)
	}
	intermediate := observation("001", agenttypes.StatusOK, now.Add(time.Second))
	if enqueue, err := store.SaveObservationIntent(intermediate); err != nil || enqueue {
		t.Fatalf("store successor: enqueue=%t err=%v", enqueue, err)
	}
	latest := observation("001", agenttypes.StatusError, now.Add(2*time.Second))
	if enqueue, err := store.SaveObservationIntent(latest); err != nil || enqueue {
		t.Fatalf("replace successor: enqueue=%t err=%v", enqueue, err)
	}
	stale := observation("001", agenttypes.StatusOK, now.Add(1500*time.Millisecond))
	if enqueue, err := store.SaveObservationIntent(stale); err != nil || enqueue {
		t.Fatalf("ignore stale successor: enqueue=%t err=%v", enqueue, err)
	}
	loaded, err := store.LoadObservationIntents()
	if err != nil || len(loaded) != 1 || loaded[0].IntentID != current.IntentID {
		t.Fatalf("current changed before ack: %#v %v", loaded, err)
	}
	promoted, err := store.ClearObservationIntent("001", current.IntentID)
	if err != nil || promoted == nil || promoted.IntentID != latest.IntentID || promoted.StatusCode != agenttypes.StatusError {
		t.Fatalf("latest successor was not atomically promoted: %#v %v", promoted, err)
	}
	loaded, err = store.LoadObservationIntents()
	if err != nil || len(loaded) != 1 || loaded[0].IntentID != latest.IntentID {
		t.Fatalf("promoted current missing: %#v %v", loaded, err)
	}
	if next, err := store.ClearObservationIntent("001", latest.IntentID); err != nil || next != nil {
		t.Fatalf("final ack failed: %#v %v", next, err)
	}
	loaded, err = store.LoadObservationIntents()
	if err != nil || len(loaded) != 0 {
		t.Fatalf("queue not empty after final ack: %#v %v", loaded, err)
	}
}

func TestWALBeginOrResumeNeverRegressesResolvedPhase(t *testing.T) {
	wal, err := NewWAL(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	candidate := NewTransition("node", "001", "rev", "token", true, true, true, "fault", time.Now().UTC())
	candidate.PolicyAction = "taint"
	started, err := wal.BeginOrResume(candidate)
	if err != nil {
		t.Fatal(err)
	}
	started.Resolved = true
	started.NotificationRequired = true
	if err := wal.Append(started); err != nil {
		t.Fatal(err)
	}
	advanced, err := wal.Advance(started, PhaseConditionApplied)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := wal.BeginOrResume(candidate)
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.Resolved || !resumed.NotificationRequired || resumed.Phase != PhaseConditionApplied {
		t.Fatalf("retry regressed durable transition: %#v", resumed)
	}
	if err := wal.Append(candidate); err == nil {
		t.Fatal("direct prepared append regressed a resolved transition")
	}
	if _, err := wal.Advance(advanced, PhasePrepared); err == nil {
		t.Fatal("phase regression was accepted")
	}
	committed, err := wal.Advance(advanced, PhaseCommitted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wal.Advance(committed, PhaseDiscarded); err != nil {
		t.Fatalf("authoritative terminal discard was rejected after a partial transition: %v", err)
	}
}

func TestWALRejectsInvalidUTF8AtEveryNewPersistenceEntry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	invalidValue := string([]byte{0xe4, 0xb8})
	if stored, err := store.SaveObservationIntent(&agenttypes.MonitorMessage{
		ID: "124", StatusCode: agenttypes.StatusOK, Value: invalidValue,
		Generation: "rev", TransitionTime: time.Now().UTC(),
	}); err == nil || stored {
		t.Fatalf("observation store accepted invalid UTF-8: stored=%t err=%v", stored, err)
	}

	wal, err := NewWAL(dir)
	if err != nil {
		t.Fatal(err)
	}
	invalid := NewTransition("node", "124", "rev", "token", true, false, false,
		invalidValue, time.Now().UTC())
	if err := wal.Append(invalid); err == nil {
		t.Fatal("Append accepted an invalid UTF-8 message")
	}
	if _, err := wal.BeginOrResume(invalid); err == nil {
		t.Fatal("BeginOrResume accepted an invalid UTF-8 message")
	}
	if _, err := wal.BeginOrResumeLegacy2048JSONMessage(invalid); err == nil {
		t.Fatal("legacy resume accepted an invalid UTF-8 candidate")
	}
	latest, err := wal.Latest()
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 0 {
		t.Fatalf("invalid transition reached durable WAL: %#v", latest)
	}
}

func TestLegacyMessageCompatibilityKeepsEveryOtherIdentityFieldStrict(t *testing.T) {
	current := NewTransition("node", "124", "rev", "token", true, true, false, "legacy", time.Now().UTC())
	current.PolicyAction = "taint"
	candidate := current
	candidate.Message = strings.Repeat("\u4e2d", 683)
	if err := sameTransitionIdentityWithLegacyMessage(current, candidate, "legacy"); err != nil {
		t.Fatalf("exact legacy message alias was rejected: %v", err)
	}

	mutations := map[string]func(*Transition){
		"transition id":   func(v *Transition) { v.TransitionID = "different" },
		"node":            func(v *Transition) { v.Node = "different" },
		"monitor id":      func(v *Transition) { v.MonitorID = "125" },
		"generation":      func(v *Transition) { v.Generation = "different" },
		"lock token":      func(v *Transition) { v.LockToken = "different" },
		"desired fault":   func(v *Transition) { v.DesiredFault = !v.DesiredFault },
		"taint required":  func(v *Transition) { v.TaintRequired = !v.TaintRequired },
		"taint removal":   func(v *Transition) { v.TaintRemovalOnly = !v.TaintRemovalOnly },
		"policy action":   func(v *Transition) { v.PolicyAction = "" },
		"transition time": func(v *Transition) { v.TransitionTime = v.TransitionTime.Add(time.Nanosecond) },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			changed := candidate
			mutate(&changed)
			if err := sameTransitionIdentityWithLegacyMessage(current, changed, "legacy"); err == nil {
				t.Fatal("legacy message alias weakened another immutable identity field")
			}
		})
	}

	unrelated := current
	unrelated.Message = "unrelated durable message"
	if err := sameTransitionIdentityWithLegacyMessage(unrelated, candidate, "legacy"); err == nil {
		t.Fatal("an unrelated durable message was accepted as the legacy alias")
	}

	wal, err := NewWAL(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	unrelated.Phase = PhasePrepared
	if err := wal.Append(unrelated); err != nil {
		t.Fatal(err)
	}
	if _, err := wal.BeginOrResumeLegacy2048JSONMessage(candidate); err == nil {
		t.Fatal("upgrade resume accepted a message not derived from the fixed legacy algorithm")
	}
}

func TestLegacyMessageAliasRequiresAnActuallySplitRune(t *testing.T) {
	t.Run("ASCII boundary stays strict", func(t *testing.T) {
		wal, err := NewWAL(filepath.Join(t.TempDir(), "state"))
		if err != nil {
			t.Fatal(err)
		}
		message := strings.Repeat("a", legacyTransitionMessageMaxBytes+1)
		candidate := NewTransition("node", "124", "rev", "token", true, false, false,
			message, time.Now().UTC())
		legacy := candidate
		legacy.Message = message[:legacyTransitionMessageMaxBytes] + utils.TruncatedSuffix
		if err := wal.Append(legacy); err != nil {
			t.Fatal(err)
		}
		if _, err := wal.BeginOrResumeLegacy2048JSONMessage(candidate); err == nil {
			t.Fatal("ASCII size-limit difference was incorrectly accepted as UTF-8 compatibility")
		}
	})

	t.Run("same prefix with noncanonical tail is rejected", func(t *testing.T) {
		wal, err := NewWAL(filepath.Join(t.TempDir(), "state"))
		if err != nil {
			t.Fatal(err)
		}
		message := strings.Repeat("\u4e2d", 683)
		candidate := NewTransition("node", "124", "rev", "token", true, false, false,
			message, time.Now().UTC())
		alias, splitRune := legacy2048JSONMessage(candidate.Message)
		if !splitRune {
			t.Fatal("fixture no longer splits a UTF-8 rune at the legacy boundary")
		}
		tampered := candidate
		tampered.Message = strings.TrimSuffix(alias, utils.TruncatedSuffix) + "different-tail"
		if err := wal.Append(tampered); err != nil {
			t.Fatal(err)
		}
		if _, err := wal.BeginOrResumeLegacy2048JSONMessage(candidate); err == nil {
			t.Fatal("same-prefix message with a noncanonical tail was accepted")
		}
	})
}

func TestFSMAndWALReplay(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	value := FSM{MonitorID: "001", Generation: "rev1", Active: false, Streak: 2}
	if err := store.SaveFSM(value); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadFSM("001")
	if err != nil || loaded.Streak != 2 {
		t.Fatalf("FSM roundtrip: %#v %v", loaded, err)
	}
	loaded.Active = true
	loaded.LockToken = "owned-by-exporter"
	if err := store.SaveFSM(loaded); err != nil {
		t.Fatal(err)
	}
	observation := loaded
	observation.Active = false
	observation.LockToken = ""
	observation.Streak = 4
	observation, err = store.SaveObservation(observation)
	if err != nil || !observation.Active || observation.LockToken != "owned-by-exporter" {
		t.Fatalf("monitor overwrote exporter-owned FSM fields: %#v %v", observation, err)
	}
	loaded = observation
	loaded.Active = false
	reset, err := store.ResetStreakWithArchive(loaded, "rev2")
	if err != nil || reset.Streak != 0 || reset.Generation != "rev2" {
		t.Fatalf("FSM migration: %#v %v", reset, err)
	}

	wal, err := NewWAL(dir)
	if err != nil {
		t.Fatal(err)
	}
	transition := NewTransition("n1", "001", "rev2", "token", true, true, true, "fault", time.Now())
	if err := wal.Append(transition); err != nil {
		t.Fatal(err)
	}
	transition, _ = wal.Advance(transition, PhaseConditionApplied)
	incomplete, err := wal.Incomplete()
	if err != nil || len(incomplete) != 1 || incomplete[0].Phase != PhaseConditionApplied {
		t.Fatalf("unexpected replay set: %#v %v", incomplete, err)
	}
	transition, _ = wal.Advance(transition, PhaseCommitted)
	incomplete, _ = wal.Incomplete()
	if len(incomplete) != 1 {
		t.Fatal("notification-required committed transition was collected before durable notification ack")
	}
	_, _ = wal.Advance(transition, PhaseNotificationAcked)
	if err := wal.Compact(); err != nil {
		t.Fatal(err)
	}
	incomplete, _ = wal.Incomplete()
	if len(incomplete) != 0 {
		t.Fatalf("completed transition remains: %#v", incomplete)
	}
}

func TestBatchMigrationRollsBackPartialReset(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	values := []FSM{
		{MonitorID: "001", Generation: "old", LockToken: "token", Streak: 2},
		{MonitorID: "002", Generation: "old", LockToken: "token", Streak: 3},
	}
	for _, value := range values {
		if err := store.SaveFSM(value); err != nil {
			t.Fatal(err)
		}
	}
	store.batchWriteHook = func(index int, _ FSM) error {
		if index == 1 {
			return fmt.Errorf("injected second write failure")
		}
		return nil
	}
	if err := store.ResetStreakBatchWithArchive(values, "new"); err == nil {
		t.Fatal("injected batch migration failure was ignored")
	}
	for _, expected := range values {
		actual, err := store.LoadFSM(expected.MonitorID)
		if err != nil {
			t.Fatal(err)
		}
		if actual.Streak != expected.Streak || actual.Generation != expected.Generation {
			t.Fatalf("partial migration was not rolled back: %#v", actual)
		}
	}
}

func TestBatchMigrationRecoveryCompletesNewGeneration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	values := []FSM{
		{MonitorID: "001", Generation: "old", LockToken: "token", Streak: 2},
		{MonitorID: "002", Generation: "old", LockToken: "token", Streak: 3},
	}
	for _, value := range values {
		if err := store.SaveFSM(value); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ResetStreakBatchWithArchive(values, "new"); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after only one of the reset files was durable.
	if err := store.SaveFSM(values[1]); err != nil {
		t.Fatal(err)
	}
	if err := store.RecoverFSMReset("new"); err != nil {
		t.Fatal(err)
	}
	for _, expected := range values {
		actual, err := store.LoadFSM(expected.MonitorID)
		if err != nil {
			t.Fatal(err)
		}
		if actual.Streak != 0 || actual.Generation != "new" {
			t.Fatalf("interrupted migration was not completed: %#v", actual)
		}
	}
	matches, err := filepath.Glob(filepath.Join(dir, "fsm-migration-transaction.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("migration transaction was not committed: %v", matches)
	}
	if err := store.RecoverFSMReset("new"); err != nil {
		t.Fatalf("completed migration recovery is not idempotent: %v", err)
	}
}

func TestBatchMigrationRecoveryRestoresOldGeneration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	values := []FSM{
		{MonitorID: "001", Generation: "old", LockToken: "token", Streak: 2},
		{MonitorID: "002", Generation: "old", LockToken: "token", Streak: 3},
	}
	for _, value := range values {
		if err := store.SaveFSM(value); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ResetStreakBatchWithArchive(values, "new"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecoverFSMReset("old"); err != nil {
		t.Fatal(err)
	}
	for _, expected := range values {
		actual, err := store.LoadFSM(expected.MonitorID)
		if err != nil {
			t.Fatal(err)
		}
		if actual.Streak != expected.Streak || actual.Generation != expected.Generation {
			t.Fatalf("interrupted migration was not rolled back: %#v", actual)
		}
	}
}

func TestConcurrentObservationAndCommitPreserveFieldOwnership(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFSM(FSM{MonitorID: "001", Generation: "rev", LockToken: "token"}); err != nil {
		t.Fatal(err)
	}
	const iterations = 40
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for index := 1; index <= iterations; index++ {
			_, err := store.SaveObservation(FSM{
				MonitorID: "001", Generation: "rev", LockToken: "token", Active: false,
				Streak: index, LastResult: "fault", LastResultAt: time.Unix(int64(index), 0).UTC(),
			})
			if err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for index := 0; index < iterations; index++ {
			if _, err := store.CommitActive("001", "rev", "token", true); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	value, err := store.LoadFSM("001")
	if err != nil {
		t.Fatal(err)
	}
	if !value.Active || value.Streak != iterations || value.LastResult != "fault" || !value.LastResultAt.Equal(time.Unix(iterations, 0).UTC()) {
		t.Fatalf("concurrent field owners lost a committed field: %#v", value)
	}
}
