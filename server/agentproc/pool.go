package agentproc

import (
	"sync"
	"time"
)

// Pooled is what a Pool keeps: a type that embeds a *Proc.
type Pooled interface {
	Process() *Proc
	Busy() bool
}

// Pool keeps the idle processes, one per conversation. A process is out of
// the pool while a turn uses it.
type Pool[T Pooled] struct {
	mu     sync.Mutex
	items  map[string]pooled[T]
	closed bool
}

type pooled[T Pooled] struct {
	v    T
	idle *time.Timer
}

func NewPool[T Pooled]() *Pool[T] { return &Pool[T]{items: map[string]pooled[T]{}} }

// Take returns the idle process of the conversation if it was started with
// key, and ends one that was not: a new model, for example, needs a new
// process. An empty key takes any.
func (p *Pool[T]) Take(conversation, key string) (T, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var zero T
	it, ok := p.items[conversation]
	if !ok {
		return zero, false
	}
	delete(p.items, conversation)
	it.idle.Stop()
	if key != "" && it.v.Process().Key != key {
		it.v.Process().Kill()
		return zero, false
	}
	return it.v, true
}

// Put keeps a process that ended a turn for the conversation's next one. It
// ends after idleFor without a turn, unless it is busy then.
func (p *Pool[T]) Put(conversation string, v T, idleFor time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, taken := p.items[conversation]; p.closed || conversation == "" || taken {
		v.Process().Kill()
		return
	}
	var idle *time.Timer
	idle = time.AfterFunc(idleFor, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if it, ok := p.items[conversation]; !ok || it.idle != idle {
			return
		}
		if v.Busy() {
			idle.Reset(idleFor)
			return
		}
		delete(p.items, conversation)
		v.Process().Kill()
	})
	p.items[conversation] = pooled[T]{v: v, idle: idle}
}

// Close ends every idle process, and those that turns give back later.
func (p *Pool[T]) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for c, it := range p.items {
		it.idle.Stop()
		it.v.Process().Kill()
		delete(p.items, c)
	}
}
