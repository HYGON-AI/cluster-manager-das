package parser

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"

	"training-analysis/internal/model"
)

// Pool owns Python child processes inside the single analyzer container.
// A Pod stream is deterministically assigned to one child so cross-line state
// is never processed concurrently by different Python processes.
type Pool struct {
	command string
	mu      sync.RWMutex
	clients []*Client
}

func NewPool(command string) *Pool { return &Pool{command: command} }

func (p *Pool) Start(ctx context.Context, workers int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.resizeLocked(ctx, workers)
}

func (p *Pool) Resize(ctx context.Context, workers int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if workers == len(p.clients) {
		return nil
	}
	return p.resizeLocked(ctx, workers)
}

func (p *Pool) resizeLocked(ctx context.Context, workers int) error {
	if workers < 1 || workers > 4 {
		return fmt.Errorf("parser worker count %d is outside [1,4]", workers)
	}
	for _, client := range p.clients {
		_ = client.Close()
	}
	p.clients = nil
	for i := 0; i < workers; i++ {
		client := New(p.command)
		if err := client.Start(ctx); err != nil {
			for _, started := range p.clients {
				_ = started.Close()
			}
			p.clients = nil
			return fmt.Errorf("start parser worker %d: %w", i, err)
		}
		p.clients = append(p.clients, client)
	}
	return nil
}

func (p *Pool) Analyze(ctx context.Context, sessionScope string, state model.ParserState, records []model.LogRecord, multilineEnabled bool) (model.ParserResult, error) {
	p.mu.RLock()
	clients := append([]*Client(nil), p.clients...)
	p.mu.RUnlock()
	if len(clients) == 0 {
		return model.ParserResult{}, fmt.Errorf("parser pool is not started")
	}
	groups := make([][]model.LogRecord, len(clients))
	states := make([]model.ParserState, len(clients))
	for i := range states {
		states[i] = model.ParserState{}
	}
	for key, frame := range state {
		worker := workerForIdentity(frame.PodUID, frame.ContainerID, len(clients))
		states[worker][key] = frame
	}
	for _, record := range records {
		worker := workerFor(record, len(clients))
		groups[worker] = append(groups[worker], record)
	}
	type result struct {
		worker int
		value  model.ParserResult
		err    error
	}
	results := make(chan result, len(clients))
	var wg sync.WaitGroup
	for worker, batch := range groups {
		if len(batch) == 0 {
			continue
		}
		sort.SliceStable(batch, func(i, j int) bool {
			if batch[i].PodUID == batch[j].PodUID {
				if batch[i].SourceOrder != "" && batch[j].SourceOrder != "" && batch[i].SourceOrder != batch[j].SourceOrder {
					return batch[i].SourceOrder < batch[j].SourceOrder
				}
				if batch[i].SeqNo != batch[j].SeqNo {
					return batch[i].SeqNo < batch[j].SeqNo
				}
			}
			return batch[i].EvidenceID < batch[j].EvidenceID
		})
		workerState := cloneState(states[worker])
		wg.Add(1)
		go func(worker int, batch []model.LogRecord, state model.ParserState) {
			defer wg.Done()
			value, err := clients[worker].AnalyzeWithMode(ctx, sessionScope, state, batch, multilineEnabled)
			results <- result{worker: worker, value: value, err: err}
		}(worker, batch, workerState)
	}
	wg.Wait()
	close(results)
	combined := model.ParserResult{NextState: cloneState(state)}
	for item := range results {
		if item.err != nil {
			return model.ParserResult{}, item.err
		}
		combined.Observations = append(combined.Observations, item.value.Observations...)
		for key, frame := range combined.NextState {
			if workerForIdentity(frame.PodUID, frame.ContainerID, len(clients)) == item.worker {
				delete(combined.NextState, key)
			}
		}
		for key, frame := range item.value.NextState {
			combined.NextState[key] = frame
		}
	}
	sort.SliceStable(combined.Observations, func(i, j int) bool {
		if combined.Observations[i].EventTime.Equal(combined.Observations[j].EventTime) {
			return combined.Observations[i].EvidenceID < combined.Observations[j].EvidenceID
		}
		return combined.Observations[i].EventTime.Before(combined.Observations[j].EventTime)
	})
	return combined, nil
}

func (p *Pool) WorkerCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.clients)
}

func (p *Pool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var first error
	for _, client := range p.clients {
		if err := client.Close(); err != nil && first == nil {
			first = err
		}
	}
	p.clients = nil
	return first
}

func workerFor(record model.LogRecord, workers int) int {
	return workerForIdentity(record.PodUID, record.ContainerID, workers)
}

func workerForIdentity(podUID, containerID string, workers int) int {
	key := podUID + "\x1f" + containerID
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % uint32(workers))
}

func cloneState(value model.ParserState) model.ParserState {
	result := model.ParserState{}
	for key, frame := range value {
		result[key] = frame
	}
	return result
}
