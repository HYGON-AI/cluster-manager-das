package state

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	internaltimezone "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/timezone"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

const (
	PhasePrepared          = "prepared"
	PhaseConditionApplied  = "condition-applied"
	PhaseTaintApplied      = "taint-applied"
	PhaseTaintRemoved      = "taint-removed"
	PhaseConditionRemoved  = "condition-removed"
	PhaseCommitted         = "committed"
	PhaseNotificationAcked = "notification-acked"
	PhaseDiscarded         = "discarded"
	durableDirectoryMode   = os.FileMode(0755)
	durableFileMode        = os.FileMode(0644)
)

var safeID = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

type FSM struct {
	SchemaVersion int       `json:"schemaVersion"`
	MonitorID     string    `json:"monitorId"`
	Generation    string    `json:"generation"`
	LockToken     string    `json:"lockToken"`
	Active        bool      `json:"active"`
	Streak        int       `json:"streak"`
	LastResult    string    `json:"lastResult"`
	LastResultAt  time.Time `json:"lastResultAt"`
	Degraded      bool      `json:"degraded,omitempty"`
}

type Store struct {
	dir            string
	mu             sync.Mutex
	batchWriteHook func(int, FSM) error
}

const observationQueueSchemaVersion = 1

const legacyTransitionMessageMaxBytes = 2048

// observationQueue is a bounded, crash-safe per-monitor queue. Current is the
// verdict being exported. Successor is the most recent valid verdict observed
// while Current is unresolved; replacing only Successor prevents an older
// recovery/fault from permanently overtaking the latest known state.
type observationQueue struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Current       *types.MonitorMessage `json:"current"`
	Successor     *types.MonitorMessage `json:"successor,omitempty"`
}

type Lease struct{ file *os.File }

// AcquireLease prevents two rolling-update Pods on the same node from writing
// the same FSM/WAL/outbox concurrently.
func (s *Store) AcquireLease() (*Lease, error) {
	file, err := os.OpenFile(filepath.Join(s.dir, "node-agent.lock"), os.O_CREATE|os.O_RDWR, durableFileMode)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(durableFileMode); err != nil {
		file.Close()
		return nil, err
	}
	if err := lockStateFile(file); err != nil {
		file.Close()
		return nil, fmt.Errorf("another node-agent owns the persistent state: %w", err)
	}
	return &Lease{file: file}, nil
}

func (l *Lease) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	if err := unlockStateFile(l.file); err != nil {
		return err
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func NewStore(dir string) (*Store, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("state directory must be absolute")
	}
	for _, path := range []string{dir, filepath.Join(dir, "fsm"), filepath.Join(dir, "pending-observation")} {
		if err := os.MkdirAll(path, durableDirectoryMode); err != nil {
			return nil, err
		}
		if err := os.Chmod(path, durableDirectoryMode); err != nil {
			return nil, err
		}
	}
	probe := filepath.Join(dir, ".write-probe")
	if err := atomicWrite(probe, []byte("ok\n"), durableFileMode); err != nil {
		return nil, fmt.Errorf("state directory is not durable/writable: %w", err)
	}
	if err := os.Remove(probe); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

func (s *Store) Directory() string { return s.dir }

// SaveObservationIntent closes the crash window between a monitor crossing its
// threshold and the in-memory exporter queue. The return value is true only
// when message became Current and must be added to the exporter queue. A later
// verdict is durably stored (and atomically replaces the previous Successor)
// but is not eligible for export until Current is acknowledged.
func (s *Store) SaveObservationIntent(message *types.MonitorMessage) (bool, error) {
	if err := validateObservation(message); err != nil {
		return false, fmt.Errorf("invalid observation intent")
	}
	if message.IntentID == "" {
		seed := fmt.Sprintf("%s\x00%d\x00%s\x00%s\x00%d", message.ID, message.StatusCode,
			message.Action, message.Generation, message.TransitionTime.UnixNano())
		digest := sha256.Sum256([]byte(seed))
		message.IntentID = hex.EncodeToString(digest[:])
	}
	path := filepath.Join(s.dir, "pending-observation", message.ID+".json")
	s.mu.Lock()
	defer s.mu.Unlock()
	queue, err := readObservationQueue(path, message.ID)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	becameCurrent := false
	copy := *message
	if queue.Current == nil {
		queue = observationQueue{SchemaVersion: observationQueueSchemaVersion, Current: &copy}
		becameCurrent = true
	} else if queue.Current.IntentID == message.IntentID ||
		(queue.Successor != nil && queue.Successor.IntentID == message.IntentID) {
		return false, nil
	} else if !message.TransitionTime.After(queue.Current.TransitionTime) ||
		(queue.Successor != nil && !message.TransitionTime.After(queue.Successor.TransitionTime)) {
		// A delayed goroutine or replay may arrive after a newer observation. The
		// successor is the chronologically latest valid verdict, not last writer.
		return false, nil
	} else {
		queue.Successor = &copy
	}
	data, err := json.MarshalIndent(queue, "", "  ")
	if err != nil {
		return false, err
	}
	return becameCurrent, atomicWrite(path, append(data, '\n'), durableFileMode)
}

func (s *Store) LoadObservationIntents() ([]*types.MonitorMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "pending-observation"))
	if err != nil {
		return nil, err
	}
	values := make([]*types.MonitorMessage, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		queue, err := readObservationQueue(filepath.Join(s.dir, "pending-observation", entry.Name()), id)
		if err != nil {
			return nil, fmt.Errorf("corrupt pending observation %s (left in place): %w", entry.Name(), err)
		}
		if queue.Current == nil {
			return nil, fmt.Errorf("invalid pending observation identity in %s", entry.Name())
		}
		value := *queue.Current
		values = append(values, &value)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].TransitionTime.Before(values[j].TransitionTime) })
	return values, nil
}

// ClearObservationIntent acknowledges Current. When Successor exists it is
// promoted in the same atomic file replacement and returned for immediate
// exporter scheduling; otherwise the queue file is durably removed.
func (s *Store) ClearObservationIntent(id, intentID string) (*types.MonitorMessage, error) {
	if !safeID.MatchString(id) || intentID == "" {
		return nil, fmt.Errorf("invalid observation intent identity")
	}
	path := filepath.Join(s.dir, "pending-observation", id+".json")
	s.mu.Lock()
	defer s.mu.Unlock()
	queue, err := readObservationQueue(path, id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if queue.Current == nil || queue.Current.IntentID != intentID {
		return nil, fmt.Errorf("pending observation %s changed before acknowledgment", id)
	}
	if queue.Successor != nil {
		promoted := *queue.Successor
		queue.Current = &promoted
		queue.Successor = nil
		data, marshalErr := json.MarshalIndent(queue, "", "  ")
		if marshalErr != nil {
			return nil, marshalErr
		}
		if err := atomicWrite(path, append(data, '\n'), durableFileMode); err != nil {
			return nil, err
		}
		return &promoted, nil
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}
	return nil, syncDirectory(filepath.Dir(path))
}

func validateObservation(value *types.MonitorMessage) error {
	if value == nil || !safeID.MatchString(value.ID) || value.Generation == "" || value.TransitionTime.IsZero() ||
		(value.StatusCode != types.StatusOK && value.StatusCode != types.StatusError) || !utf8.ValidString(value.Value) {
		return fmt.Errorf("invalid observation")
	}
	return nil
}

func readObservationQueue(path, id string) (observationQueue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return observationQueue{}, err
	}
	var queue observationQueue
	if err := json.Unmarshal(data, &queue); err != nil {
		return observationQueue{}, err
	}
	// Read the pre-queue format for upgrade safety. The first rewrite converts
	// it to the current+successor envelope without losing the intent.
	if queue.SchemaVersion == 0 && queue.Current == nil {
		var legacy types.MonitorMessage
		if err := json.Unmarshal(data, &legacy); err != nil {
			return observationQueue{}, err
		}
		if err := validateObservation(&legacy); err != nil || legacy.IntentID == "" || legacy.ID != id {
			return observationQueue{}, fmt.Errorf("invalid legacy observation queue")
		}
		return observationQueue{SchemaVersion: observationQueueSchemaVersion, Current: &legacy}, nil
	}
	if queue.SchemaVersion != observationQueueSchemaVersion || queue.Current == nil {
		return observationQueue{}, fmt.Errorf("invalid observation queue schema")
	}
	for _, value := range []*types.MonitorMessage{queue.Current, queue.Successor} {
		if value == nil {
			continue
		}
		if err := validateObservation(value); err != nil || value.IntentID == "" || value.ID != id {
			return observationQueue{}, fmt.Errorf("invalid observation queue entry")
		}
	}
	return queue, nil
}

func (s *Store) LoadFSM(id string) (FSM, error) {
	if !safeID.MatchString(id) {
		return FSM{}, fmt.Errorf("invalid monitor id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "fsm", id+".json"))
	if err != nil {
		return FSM{}, err
	}
	var value FSM
	if err := json.Unmarshal(data, &value); err != nil {
		return FSM{}, fmt.Errorf("corrupt fsm for %s (left in place): %w", id, err)
	}
	if value.MonitorID != id || value.SchemaVersion != 1 {
		return FSM{}, fmt.Errorf("invalid fsm identity/schema for %s", id)
	}
	return value, nil
}

func (s *Store) SaveFSM(value FSM) error {
	if !safeID.MatchString(value.MonitorID) {
		return fmt.Errorf("invalid monitor id %q", value.MonitorID)
	}
	value.SchemaVersion = 1
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return atomicWrite(filepath.Join(s.dir, "fsm", value.MonitorID+".json"), append(data, '\n'), durableFileMode)
}

// SaveObservation lets the monitor own streak/result fields while preserving
// Active and LockToken, which are exclusively owned by the committed exporter.
func (s *Store) SaveObservation(value FSM) (FSM, error) {
	if !safeID.MatchString(value.MonitorID) {
		return value, fmt.Errorf("invalid monitor id %q", value.MonitorID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, "fsm", value.MonitorID+".json")
	if data, err := os.ReadFile(path); err == nil {
		var current FSM
		if err := json.Unmarshal(data, &current); err != nil {
			return value, fmt.Errorf("corrupt fsm for %s (left in place): %w", value.MonitorID, err)
		}
		if current.LockToken != "" && value.LockToken != "" && current.LockToken != value.LockToken {
			return value, fmt.Errorf("FSM fencing token mismatch for %s", value.MonitorID)
		}
		value.Active = current.Active
		if value.LockToken == "" {
			value.LockToken = current.LockToken
		}
	}
	value.SchemaVersion = 1
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return value, err
	}
	return value, atomicWrite(path, append(data, '\n'), durableFileMode)
}

// CommitActive atomically updates exporter-owned FSM fields while preserving
// the latest monitor-owned observation fields. Keeping the read and write
// under one lock prevents a script result and Kubernetes commit from
// overwriting each other with stale whole-file snapshots.
func (s *Store) CommitActive(id, generation, lockToken string, active bool) (FSM, error) {
	if !safeID.MatchString(id) || generation == "" || lockToken == "" {
		return FSM{}, fmt.Errorf("invalid committed FSM identity")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, "fsm", id+".json")
	value := FSM{SchemaVersion: 1, MonitorID: id}
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &value); err != nil {
			return FSM{}, fmt.Errorf("corrupt fsm for %s (left in place): %w", id, err)
		}
		if value.SchemaVersion != 1 || value.MonitorID != id {
			return FSM{}, fmt.Errorf("invalid fsm identity/schema for %s", id)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return FSM{}, err
	}
	if value.LockToken != "" && value.LockToken != lockToken {
		return FSM{}, fmt.Errorf("FSM fencing token mismatch for %s", id)
	}
	value.SchemaVersion = 1
	value.MonitorID = id
	value.Generation = generation
	value.LockToken = lockToken
	value.Active = active
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return FSM{}, err
	}
	return value, atomicWrite(path, append(encoded, '\n'), durableFileMode)
}

type MigrationArchive struct {
	ArchivedAt    time.Time `json:"archivedAt"`
	OldGeneration string    `json:"oldGeneration"`
	NewGeneration string    `json:"newGeneration"`
	Old           FSM       `json:"old"`
}

type FSMResetTransaction struct {
	SchemaVersion int       `json:"schemaVersion"`
	NewGeneration string    `json:"newGeneration"`
	Originals     []FSM     `json:"originals"`
	PreparedAt    time.Time `json:"preparedAt"`
}

// ResetStreakWithArchive is the only online migration permitted for a
// non-active pre-threshold streak. The evidence is fsynced before state reset.
func (s *Store) ResetStreakWithArchive(value FSM, newGeneration string) (FSM, error) {
	if value.Active {
		return value, fmt.Errorf("refusing to reset active monitor %s", value.MonitorID)
	}
	archive := MigrationArchive{
		ArchivedAt: internaltimezone.Now(), OldGeneration: value.Generation,
		NewGeneration: newGeneration, Old: value,
	}
	line, err := json.Marshal(archive)
	if err != nil {
		return value, err
	}
	s.mu.Lock()
	f, err := os.OpenFile(filepath.Join(s.dir, "fsm-migration-archive.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, durableFileMode)
	if err != nil {
		s.mu.Unlock()
		return value, err
	}
	if err := f.Chmod(durableFileMode); err != nil {
		f.Close()
		s.mu.Unlock()
		return value, err
	}
	if err == nil {
		_, err = f.Write(append(line, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	s.mu.Unlock()
	if err != nil {
		return value, err
	}
	if closeErr != nil {
		return value, closeErr
	}
	value.Streak = 0
	value.Generation = newGeneration
	return value, s.SaveFSM(value)
}

// ResetStreakBatchWithArchive applies all non-active FSM resets as one
// recoverable transaction. Every original is captured before any reset; if a
// later write fails, earlier files are restored before returning an error.
func (s *Store) ResetStreakBatchWithArchive(values []FSM, newGeneration string) error {
	if len(values) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	originalData := make(map[string][]byte, len(values))
	originals := make([]FSM, 0, len(values))
	var archiveData []byte
	for _, value := range values {
		if value.Active || !safeID.MatchString(value.MonitorID) {
			return fmt.Errorf("invalid active/bad monitor in FSM migration: %s", value.MonitorID)
		}
		path := filepath.Join(s.dir, "fsm", value.MonitorID+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var current FSM
		if err := json.Unmarshal(data, &current); err != nil {
			return err
		}
		if current.MonitorID != value.MonitorID || current.Streak != value.Streak || current.Generation != value.Generation {
			return fmt.Errorf("FSM %s changed while preparing migration", value.MonitorID)
		}
		originalData[value.MonitorID] = data
		originals = append(originals, current)
		archive := MigrationArchive{
			ArchivedAt: internaltimezone.Now(), OldGeneration: value.Generation,
			NewGeneration: newGeneration, Old: value,
		}
		line, err := json.Marshal(archive)
		if err != nil {
			return err
		}
		archiveData = append(archiveData, line...)
		archiveData = append(archiveData, '\n')
	}
	transaction := FSMResetTransaction{
		SchemaVersion: 1, NewGeneration: newGeneration, Originals: originals, PreparedAt: internaltimezone.Now(),
	}
	transactionData, err := json.MarshalIndent(transaction, "", "  ")
	if err != nil {
		return err
	}
	transactionPath := filepath.Join(s.dir, "fsm-migration-transaction.json")
	if _, err := os.Stat(transactionPath); err == nil {
		return fmt.Errorf("an FSM migration transaction is already pending")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := atomicWrite(transactionPath, append(transactionData, '\n'), durableFileMode); err != nil {
		return err
	}
	cleanupPreparedTransaction := func(cause error) error {
		if err := os.Remove(transactionPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("migration preparation failed (%v) and transaction cleanup failed: %w", cause, err)
		}
		if err := syncDirectory(filepath.Dir(transactionPath)); err != nil {
			return fmt.Errorf("migration preparation failed (%v) and transaction directory sync failed: %w", cause, err)
		}
		return cause
	}
	archivePath := filepath.Join(s.dir, "fsm-migration-archive.jsonl")
	archiveFile, err := os.OpenFile(archivePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, durableFileMode)
	if err != nil {
		return cleanupPreparedTransaction(err)
	}
	if err := archiveFile.Chmod(durableFileMode); err != nil {
		archiveFile.Close()
		return cleanupPreparedTransaction(err)
	}
	_, writeErr := archiveFile.Write(archiveData)
	if writeErr == nil {
		writeErr = archiveFile.Sync()
	}
	closeErr := archiveFile.Close()
	if writeErr != nil {
		return cleanupPreparedTransaction(writeErr)
	}
	if closeErr != nil {
		return cleanupPreparedTransaction(closeErr)
	}
	if err := syncDirectory(filepath.Dir(archivePath)); err != nil {
		return cleanupPreparedTransaction(err)
	}

	rollback := func(cause error) error {
		var rollbackErr error
		// Restore every original, not just writes known to have returned success.
		// atomicWrite may rename successfully and then fail while syncing the
		// directory, so a returned error does not prove that the old bytes remain.
		for index := len(originals) - 1; index >= 0; index-- {
			id := originals[index].MonitorID
			if err := atomicWrite(filepath.Join(s.dir, "fsm", id+".json"), originalData[id], durableFileMode); err != nil && rollbackErr == nil {
				rollbackErr = err
			}
		}
		if rollbackErr != nil {
			return fmt.Errorf("migration failed (%v) and rollback failed: %w", cause, rollbackErr)
		}
		if err := os.Remove(transactionPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("migration failed (%v) and transaction cleanup failed: %w", cause, err)
		}
		_ = syncDirectory(filepath.Dir(transactionPath))
		return cause
	}
	for index, value := range values {
		if s.batchWriteHook != nil {
			if err := s.batchWriteHook(index, value); err != nil {
				return rollback(err)
			}
		}
		value.Streak = 0
		value.Generation = newGeneration
		value.SchemaVersion = 1
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return rollback(err)
		}
		if err := atomicWrite(filepath.Join(s.dir, "fsm", value.MonitorID+".json"), append(data, '\n'), durableFileMode); err != nil {
			return rollback(err)
		}
	}
	return nil
}

// RecoverFSMReset makes an interrupted batch deterministic. If the mounted
// bundle is the intended generation all resets are completed idempotently;
// otherwise every original FSM is restored.
func (s *Store) RecoverFSMReset(expectedGeneration string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, "fsm-migration-transaction.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var transaction FSMResetTransaction
	if err := json.Unmarshal(data, &transaction); err != nil {
		return fmt.Errorf("corrupt FSM migration transaction (left in place): %w", err)
	}
	if transaction.SchemaVersion != 1 || transaction.NewGeneration == "" {
		return fmt.Errorf("invalid FSM migration transaction")
	}
	seen := make(map[string]struct{}, len(transaction.Originals))
	for _, original := range transaction.Originals {
		if original.Active || !safeID.MatchString(original.MonitorID) {
			return fmt.Errorf("invalid FSM migration original %q", original.MonitorID)
		}
		if _, duplicate := seen[original.MonitorID]; duplicate {
			return fmt.Errorf("duplicate FSM migration original %q", original.MonitorID)
		}
		seen[original.MonitorID] = struct{}{}
		value := original
		if expectedGeneration == transaction.NewGeneration {
			value.Generation = transaction.NewGeneration
			value.Streak = 0
		}
		encoded, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		if err := atomicWrite(filepath.Join(s.dir, "fsm", value.MonitorID+".json"), append(encoded, '\n'), durableFileMode); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func (s *Store) CommitFSMReset(generation string) error {
	return s.RecoverFSMReset(generation)
}

func (s *Store) RollbackFSMReset() error {
	return s.RecoverFSMReset("")
}

type Transition struct {
	TransitionID         string    `json:"transitionId"`
	Node                 string    `json:"node"`
	MonitorID            string    `json:"monitorId"`
	Generation           string    `json:"generation"`
	LockToken            string    `json:"lockToken"`
	DesiredFault         bool      `json:"desiredFault"`
	TaintRequired        bool      `json:"taintRequired"`
	TaintRemovalOnly     bool      `json:"taintRemovalOnly,omitempty"`
	PolicyAction         string    `json:"policyAction,omitempty"`
	NotificationRequired bool      `json:"notificationRequired"`
	Resolved             bool      `json:"resolved"`
	Message              string    `json:"message,omitempty"`
	TransitionTime       time.Time `json:"transitionTime"`
	Phase                string    `json:"phase"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

func NewTransition(node, id, generation, token string, desiredFault, taintRequired, notify bool, message string, at time.Time) Transition {
	if at.IsZero() {
		at = internaltimezone.Now()
	}
	seed := fmt.Sprintf("%s\x00%s\x00%s\x00%t\x00%d", node, id, generation, desiredFault, at.UnixNano())
	sum := sha256.Sum256([]byte(seed))
	return Transition{
		TransitionID:         hex.EncodeToString(sum[:]),
		Node:                 node,
		MonitorID:            id,
		Generation:           generation,
		LockToken:            token,
		DesiredFault:         desiredFault,
		TaintRequired:        taintRequired,
		NotificationRequired: notify,
		Resolved:             true,
		Message:              message,
		TransitionTime:       internaltimezone.InBeijing(at),
		Phase:                PhasePrepared,
		UpdatedAt:            internaltimezone.Now(),
	}
}

type WAL struct {
	path string
	mu   sync.Mutex
}

func NewWAL(dir string) (*WAL, error) {
	if err := os.MkdirAll(dir, durableDirectoryMode); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, durableDirectoryMode); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "state-transition.wal")
	_, statErr := os.Stat(path)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		return nil, statErr
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, durableFileMode)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(durableFileMode); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if created {
		if err := syncDirectory(dir); err != nil {
			return nil, err
		}
	}
	return &WAL{path: path}, nil
}

func (w *WAL) Append(value Transition) error {
	if value.TransitionID == "" || !safeID.MatchString(value.MonitorID) || !utf8.ValidString(value.Message) {
		return fmt.Errorf("invalid transition identity")
	}
	if !validPhase(value.Phase) {
		return fmt.Errorf("invalid WAL phase %q", value.Phase)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	latest, err := w.latestUnlocked()
	if err != nil {
		return err
	}
	if current, exists := latest[value.TransitionID]; exists {
		if err := sameTransitionIdentity(current, value); err != nil {
			return err
		}
		if !validPhaseProgress(current.Phase, value.Phase) {
			return fmt.Errorf("WAL transition %s cannot regress from %s to %s", value.TransitionID, current.Phase, value.Phase)
		}
		if current.Resolved && !value.Resolved {
			return fmt.Errorf("WAL transition %s cannot become unresolved", value.TransitionID)
		}
		if current.NotificationRequired && !value.NotificationRequired {
			return fmt.Errorf("WAL transition %s cannot drop its notification intent", value.TransitionID)
		}
	}
	return w.appendUnlocked(value)
}

// BeginOrResume creates a prepared transition once. Retries with the same
// identity resume the latest durable phase instead of overwriting it with a
// fresh unresolved prepared record.
func (w *WAL) BeginOrResume(candidate Transition) (Transition, error) {
	return w.beginOrResume(candidate, "", false)
}

// BeginOrResumeLegacy2048JSONMessage is the upgrade-only form used by the
// exporter. It derives the sole accepted alias itself only when byte 2048
// actually splits a rune: the exact old slice after encoding/json UTF-8
// normalization. Every other immutable identity field remains strict, and
// the durable transition (not the new candidate) is returned thereafter.
func (w *WAL) BeginOrResumeLegacy2048JSONMessage(candidate Transition) (Transition, error) {
	if !utf8.ValidString(candidate.Message) {
		return candidate, fmt.Errorf("invalid UTF-8 transition message")
	}
	legacyMessage, splitRune := legacy2048JSONMessage(candidate.Message)
	return w.beginOrResume(candidate, legacyMessage, splitRune)
}

func (w *WAL) beginOrResume(candidate Transition, legacyMessage string, allowLegacyMessage bool) (Transition, error) {
	if candidate.TransitionID == "" || !safeID.MatchString(candidate.MonitorID) || candidate.Phase != PhasePrepared ||
		!utf8.ValidString(candidate.Message) {
		return candidate, fmt.Errorf("invalid prepared transition identity")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	latest, err := w.latestUnlocked()
	if err != nil {
		return candidate, err
	}
	if current, exists := latest[candidate.TransitionID]; exists {
		identityErr := sameTransitionIdentity(current, candidate)
		if identityErr != nil && (!allowLegacyMessage ||
			sameTransitionIdentityWithLegacyMessage(current, candidate, legacyMessage) != nil) {
			return candidate, identityErr
		}
		return current, nil
	}
	if err := w.appendUnlocked(candidate); err != nil {
		return candidate, err
	}
	return candidate, nil
}

func (w *WAL) appendUnlocked(value Transition) error {
	if !utf8.ValidString(value.Message) {
		return fmt.Errorf("invalid UTF-8 transition message")
	}
	value.UpdatedAt = internaltimezone.Now()
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, durableFileMode)
	if err != nil {
		return err
	}
	if err := f.Chmod(durableFileMode); err != nil {
		f.Close()
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (w *WAL) Advance(value Transition, phase string) (Transition, error) {
	if !validPhase(phase) {
		return value, fmt.Errorf("invalid WAL phase %q", phase)
	}
	value.Phase = phase
	return value, w.Append(value)
}

func (w *WAL) Latest() (map[string]Transition, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.latestUnlocked()
}

func (w *WAL) Incomplete() ([]Transition, error) {
	latest, err := w.Latest()
	if err != nil {
		return nil, err
	}
	results := make([]Transition, 0)
	for _, value := range latest {
		if Terminal(value) {
			continue
		}
		results = append(results, value)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].TransitionTime.Before(results[j].TransitionTime) })
	return results, nil
}

func (w *WAL) Compact() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	latest, err := w.latestUnlocked()
	if err != nil {
		return err
	}
	values := make([]Transition, 0, len(latest))
	for _, value := range latest {
		if Terminal(value) {
			continue
		}
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].TransitionTime.Before(values[j].TransitionTime) })
	var data []byte
	for _, value := range values {
		line, marshalErr := json.Marshal(value)
		if marshalErr != nil {
			return marshalErr
		}
		data = append(data, line...)
		data = append(data, '\n')
	}
	return atomicWrite(w.path, data, durableFileMode)
}

func (w *WAL) latestUnlocked() (map[string]Transition, error) {
	f, err := os.Open(w.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	latest := make(map[string]Transition)
	scanner := bufio.NewScanner(f)
	buffer := make([]byte, 64*1024)
	scanner.Buffer(buffer, 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		if len(scanner.Bytes()) == 0 {
			continue
		}
		var value Transition
		if err := json.Unmarshal(scanner.Bytes(), &value); err != nil {
			return nil, fmt.Errorf("corrupt WAL line %d (left in place): %w", line, err)
		}
		latest[value.TransitionID] = value
	}
	return latest, scanner.Err()
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, durableDirectoryMode); err != nil {
		return err
	}
	if err := os.Chmod(dir, durableDirectoryMode); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func validPhase(phase string) bool {
	switch phase {
	case PhasePrepared, PhaseConditionApplied, PhaseTaintApplied, PhaseTaintRemoved,
		PhaseConditionRemoved, PhaseCommitted, PhaseNotificationAcked, PhaseDiscarded:
		return true
	default:
		return false
	}
}

func validPhaseProgress(from, to string) bool {
	if from == to {
		return true
	}
	if to == PhaseDiscarded {
		return from != PhaseNotificationAcked
	}
	switch from {
	case PhasePrepared:
		return to == PhaseConditionApplied || to == PhaseTaintRemoved || to == PhaseConditionRemoved ||
			to == PhaseCommitted
	case PhaseConditionApplied:
		return to == PhaseTaintApplied || to == PhaseCommitted
	case PhaseTaintApplied:
		return to == PhaseCommitted
	case PhaseTaintRemoved:
		return to == PhaseConditionRemoved || to == PhaseCommitted
	case PhaseConditionRemoved:
		return to == PhaseCommitted
	case PhaseCommitted:
		return to == PhaseNotificationAcked
	default:
		return false
	}
}

func sameTransitionIdentity(current, candidate Transition) error {
	if !sameTransitionIdentityExceptMessage(current, candidate) || current.Message != candidate.Message {
		return fmt.Errorf("WAL transition %s immutable identity changed", candidate.TransitionID)
	}
	return nil
}

func sameTransitionIdentityWithLegacyMessage(current, candidate Transition, legacyMessage string) error {
	if !sameTransitionIdentityExceptMessage(current, candidate) || current.Message != legacyMessage {
		return fmt.Errorf("WAL transition %s immutable identity changed", candidate.TransitionID)
	}
	return nil
}

func legacy2048JSONMessage(value string) (string, bool) {
	if len(value) <= legacyTransitionMessageMaxBytes {
		return "", false
	}
	prefix := value[:legacyTransitionMessageMaxBytes]
	if utf8.ValidString(prefix) {
		// A valid boundary is only a historical size-limit difference, not the
		// UTF-8 corruption this compatibility path is allowed to repair.
		return "", false
	}
	legacy := prefix + utils.TruncatedSuffix
	return utils.NormalizeUTF8(legacy), true
}

func sameTransitionIdentityExceptMessage(current, candidate Transition) bool {
	return current.TransitionID == candidate.TransitionID && current.Node == candidate.Node &&
		current.MonitorID == candidate.MonitorID && current.Generation == candidate.Generation &&
		current.LockToken == candidate.LockToken && current.DesiredFault == candidate.DesiredFault &&
		current.TaintRequired == candidate.TaintRequired && current.TaintRemovalOnly == candidate.TaintRemovalOnly &&
		current.PolicyAction == candidate.PolicyAction && current.TransitionTime.Equal(candidate.TransitionTime)
}

// Terminal reports whether no core or notification work remains.
func Terminal(value Transition) bool {
	return value.Phase == PhaseDiscarded || value.Phase == PhaseNotificationAcked ||
		(value.Phase == PhaseCommitted && !value.NotificationRequired)
}

func IsNotExist(err error) bool { return errors.Is(err, os.ErrNotExist) }
