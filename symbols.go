package datalog

// symbols gives each value a number, from 1. It never forgets one.
type symbols struct {
	values []Value
	number map[Value]uint32
}

func newSymbols() *symbols { return &symbols{number: map[Value]uint32{}} }

func (s *symbols) of(v Value) uint32 {
	n, ok := s.number[v]
	if !ok {
		s.values = append(s.values, v)
		n = uint32(len(s.values)) // #nosec G115 -- memory ends before
		s.number[v] = n
	}
	return n
}

func (s *symbols) value(n uint32) Value { return s.values[n-1] }
