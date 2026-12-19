package remediator

import (
	"fmt"
	"sync"
)

// Registry holds the available remediators, in registration order.
type Registry struct {
	mu    sync.RWMutex
	byKey map[string]Remediator
	order []string
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{byKey: map[string]Remediator{}}
}

// Register adds a remediator. Names must be unique and non-empty.
func (r *Registry) Register(rem Remediator) error {
	name := rem.Name()
	if name == "" {
		return fmt.Errorf("remediator has an empty name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byKey[name]; exists {
		return fmt.Errorf("remediator %q is already registered", name)
	}
	r.byKey[name] = rem
	r.order = append(r.order, name)
	return nil
}

// MustRegister is Register for startup code: it panics on error.
func (r *Registry) MustRegister(rems ...Remediator) {
	for _, rem := range rems {
		if err := r.Register(rem); err != nil {
			panic(err)
		}
	}
}

// Get returns the remediator with this name.
func (r *Registry) Get(name string) (Remediator, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rem, ok := r.byKey[name]
	return rem, ok
}

// All returns every remediator, in registration order.
func (r *Registry) All() []Remediator {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Remediator, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.byKey[name])
	}
	return out
}
