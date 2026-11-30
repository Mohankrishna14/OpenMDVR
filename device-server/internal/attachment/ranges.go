package attachment

import (
	"sort"
	"sync"
	"time"
)

// span is a byte range [off, off+n).
type span struct{ off, n uint32 }

// ranges tracks which parts of a file have arrived.
type ranges struct{ s []span }

// add records [off, off+n) as received, merging overlapping or adjacent spans.
func (r *ranges) add(off, n uint32) {
	if n == 0 {
		return
	}
	r.s = append(r.s, span{off, n})
	sort.Slice(r.s, func(i, j int) bool { return r.s[i].off < r.s[j].off })
	out := r.s[:1]
	for _, x := range r.s[1:] {
		last := &out[len(out)-1]
		if uint64(x.off) <= uint64(last.off)+uint64(last.n) {
			if e := uint64(x.off) + uint64(x.n); e > uint64(last.off)+uint64(last.n) {
				last.n = uint32(e - uint64(last.off))
			}
			continue
		}
		out = append(out, x)
	}
	r.s = out
}

// gaps returns the parts of [0,size) not received yet.
func (r *ranges) gaps(size uint32) []span {
	var g []span
	var pos uint32
	for _, x := range r.s {
		if x.off > pos {
			g = append(g, span{pos, x.off - pos})
		}
		if e := x.off + x.n; e > pos {
			pos = e
		}
	}
	if pos < size {
		g = append(g, span{pos, size - pos})
	}
	return g
}

// MemoryRegistry is a Registry that keeps pending uploads in memory until they
// expire. It is safe for concurrent use.
type MemoryRegistry struct {
	mu sync.Mutex
	m  map[string]Expectation
}

// NewMemoryRegistry returns an empty registry.
func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{m: map[string]Expectation{}}
}

// Add registers an expectation (replacing one with the same alarm number) and
// drops expired entries.
func (r *MemoryRegistry) Add(e Expectation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for k, v := range r.m {
		if !v.Expires.IsZero() && now.After(v.Expires) {
			delete(r.m, k)
		}
	}
	r.m[e.AlarmNumber] = e
}

// Lookup implements Registry.
func (r *MemoryRegistry) Lookup(n string) (Expectation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.m[n]
	return e, ok
}
