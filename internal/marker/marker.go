package marker

import "sync"

type Registry struct {
	mu      sync.Mutex
	names   []string
	indices map[string]int
}

func New() *Registry {
	return &Registry{indices: make(map[string]int)}
}

// Register returns the bit position for the given marker name, adding it if new.
func (r *Registry) Register(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if idx, ok := r.indices[name]; ok {
		return idx
	}
	if len(r.names) >= 64 {
		panic("marker registry full: max 64 markers")
	}
	idx := len(r.names)
	r.names = append(r.names, name)
	r.indices[name] = idx
	return idx
}

// ToBitmask converts marker names to a bitmask. Unknown names are ignored.
func (r *Registry) ToBitmask(names []string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	var mask uint64
	for _, n := range names {
		if idx, ok := r.indices[n]; ok {
			mask |= 1 << idx
		}
	}
	return mask
}

// Encode converts marker names to a bitmask, registering any new names.
func (r *Registry) Encode(names []string) uint64 {
	var mask uint64
	for _, n := range names {
		idx := r.Register(n)
		mask |= 1 << idx
	}
	return mask
}

// Names returns a copy of the registered marker names in order.
func (r *Registry) Names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.names))
	copy(out, r.names)
	return out
}

// RestoreFrom replaces the registry contents with the given names.
func (r *Registry) RestoreFrom(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.names = make([]string, len(names))
	copy(r.names, names)
	r.indices = make(map[string]int, len(names))
	for i, n := range names {
		r.indices[n] = i
	}
}
