package service

import (
	"container/list"
	"sync"
	"time"
)

type catalogueRequest struct {
	id       string
	forcedAt time.Time // zero for ordinary scan notifications
}

type catalogueRetry struct {
	request catalogueRequest
	due     time.Time
}

type catalogueIndexQueue struct {
	mu       sync.Mutex
	wake     chan struct{}
	ready    []string
	requests map[string]time.Time
	// All retries have the same delay. Appending under the lock keeps this list in deadline order.
	retries   list.List
	retryByID map[string]*list.Element
}

func (q *catalogueIndexQueue) enqueue(ids []string, force bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var forcedAt time.Time
	if force {
		forcedAt = time.Now()
	}
	for _, id := range ids {
		if id != "" {
			q.addReady(catalogueRequest{id: id, forcedAt: forcedAt})
		}
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Caller holds mu. An ordinary scan cannot erase an explicit refresh.
func (q *catalogueIndexQueue) addReady(r catalogueRequest) {
	old, exists := q.requests[r.id]
	if !exists {
		if q.requests == nil {
			q.requests = make(map[string]time.Time)
		}
		q.ready = append(q.ready, r.id)
	}
	if !exists || r.forcedAt.After(old) {
		q.requests[r.id] = r.forcedAt
	}
}

func (q *catalogueIndexQueue) restore(batch []catalogueRequest) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, r := range batch {
		q.addReady(r)
	}
}

// Scheduled by the worker. Keep the delayed retry even if a scan arrives early.
func (q *catalogueIndexQueue) retry(id string, force bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	item := catalogueRetry{request: catalogueRequest{id: id}, due: now.Add(time.Hour)}
	if force {
		item.request.forcedAt = now
	}
	if prev := q.retryByID[id]; prev != nil {
		if !force {
			item.request.forcedAt = prev.Value.(catalogueRetry).request.forcedAt
		}
		prev.Value = item
		q.retries.MoveToBack(prev)
		return
	}
	if q.retryByID == nil {
		q.retryByID = make(map[string]*list.Element)
	}
	q.retryByID[id] = q.retries.PushBack(item)
}

func (q *catalogueIndexQueue) take(now time.Time) ([]catalogueRequest, time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var next time.Time
	for front := q.retries.Front(); front != nil; front = q.retries.Front() {
		retry := front.Value.(catalogueRetry)
		if retry.due.After(now) {
			next = retry.due
			break
		}
		q.addReady(retry.request)
		q.retries.Remove(front)
		delete(q.retryByID, retry.request.id)
	}
	n := min(len(q.ready), catalogueIndexBatchSize)
	batch := make([]catalogueRequest, 0, n)
	for _, id := range q.ready[:n] {
		batch = append(batch, catalogueRequest{id: id, forcedAt: q.requests[id]})
		delete(q.requests, id)
	}
	clear(q.ready[:n])
	q.ready = q.ready[n:]
	if len(q.ready) == 0 {
		q.ready = nil
	}
	return batch, next
}
