// Package pipeline implements Milestone 4 high-throughput IM write decoupling
// (Redis atomic seq + NATS JetStream sharded durable stream + batch persister)
// and reconnect-storm read acceleration (Redis recent-N message hot cache + singleflight sync).
package pipeline

import "sync"

type flightCall[T any] struct {
	wg  sync.WaitGroup
	val T
	err error
}

// FlightGroup deduplicates concurrent identical calls (such as reconnect-storm sync requests
// for the same conversation & cursor) so storage is queried at most once per in-flight window.
type FlightGroup[T any] struct {
	mu sync.Mutex
	m  map[string]*flightCall[T]
}

// Do executes fn for key, sharing the result with any concurrent callers waiting on the same key.
// shared reports whether the caller joined an already in-flight execution.
func (g *FlightGroup[T]) Do(key string, fn func() (T, error)) (val T, shared bool, err error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[string]*flightCall[T])
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, true, c.err
	}
	c := &flightCall[T]{}
	c.wg.Add(1)
	g.m[key] = c
	g.mu.Unlock()

	defer func() {
		c.wg.Done()
		g.mu.Lock()
		delete(g.m, key)
		g.mu.Unlock()
	}()

	c.val, c.err = fn()
	return c.val, false, c.err
}
