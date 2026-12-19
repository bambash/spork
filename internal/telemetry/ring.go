package telemetry

// ring holds the last samples, up to its size, oldest first. It is not safe
// for use by several goroutines: the Sampler guards it.
type ring struct {
	items []Sample
	// next is the place of the next sample.
	next int
	// full says that every place holds a sample.
	full bool
}

// newRing returns a ring of size places. size is 1 or more.
func newRing(size int) ring {
	return ring{items: make([]Sample, size)}
}

// add puts a sample in the ring. When the ring is full, the sample takes the
// place of the oldest one.
func (r *ring) add(sample Sample) {
	r.items[r.next] = sample
	r.next = (r.next + 1) % len(r.items)
	if r.next == 0 {
		r.full = true
	}
}

// count returns the number of samples in the ring.
func (r *ring) count() int {
	if r.full {
		return len(r.items)
	}
	return r.next
}

// last returns the newest sample, and false when the ring is empty.
func (r *ring) last() (Sample, bool) {
	if r.count() == 0 {
		return Sample{}, false
	}
	return r.items[(r.next-1+len(r.items))%len(r.items)], true
}

// all returns a copy of the samples, oldest first. It is never nil.
func (r *ring) all() []Sample {
	out := make([]Sample, 0, r.count())
	if r.full {
		out = append(out, r.items[r.next:]...)
	}
	return append(out, r.items[:r.next]...)
}
