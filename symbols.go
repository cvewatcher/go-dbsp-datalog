package datalog

import (
	"hash/maphash"
	"sync"
)

// symbols gives each value a number, from 1. It never forgets one. The goroutines of a step
// share it.
type symbols struct {
	lock   sync.RWMutex
	values []Value
	seed   maphash.Seed
	index  []uint32 // numbers by the hash of their value, then the next free place; 0 is free
}

func newSymbols() *symbols {
	return &symbols{
		seed:  maphash.MakeSeed(),
		index: make([]uint32, 64),
	}
}

func (s *symbols) of(v Value) uint32 {
	s.lock.RLock()
	n := s.index[s.find(v)]
	s.lock.RUnlock()
	if n != 0 {
		return n
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.add(v)
}

func (s *symbols) add(v Value) uint32 {
	at := s.find(v)
	if n := s.index[at]; n != 0 {
		return n // another goroutine did
	}
	s.values = append(s.values, v)
	n := uint32(len(s.values)) // #nosec G115 -- memory ends before
	s.index[at] = n
	if 2*len(s.values) > len(s.index) {
		s.index = make([]uint32, 2*len(s.index))
		for i, v := range s.values {
			s.index[s.find(v)] = uint32(i + 1) // #nosec G115 -- the same
		}
	}
	return n
}

// find gives the place of a value in the index, or the free one where it goes.
func (s *symbols) find(v Value) int {
	last := uint64(len(s.index) - 1) // #nosec G115 -- never empty
	at := maphash.Comparable(s.seed, v) & last
	for s.index[at] != 0 && s.values[s.index[at]-1] != v {
		at = (at + 1) & last
	}
	return int(at) // #nosec G115 -- less than the length
}

func (s *symbols) value(n uint32) Value {
	s.lock.RLock()
	defer s.lock.RUnlock()
	return s.values[n-1]
}
