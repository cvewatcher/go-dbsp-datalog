package datalog

import (
	"iter"
	"math"
	"math/big"
)

// of gives the result, if there is one.
func (o Arithmetic) of(a, b Value) (Value, bool) {
	if a.kind != NumberKind || b.kind != NumberKind {
		return Value{}, false
	}
	n, ok := o.numbers(a.number, b.number)
	return Number(n), ok
}

func (o Arithmetic) numbers(a, b int64) (n int64, ok bool) {
	switch o {
	case Sum:
		n = a + b
		return n, (n > a) == (b > 0)

	case Difference:
		n = a - b
		return n, (n < a) == (b > 0)

	case Product:
		if a == 0 || b == 0 {
			return 0, true
		}
		n = a * b
		return n, n/b == a && (a != -1 || b != math.MinInt64) && (b != -1 || a != math.MinInt64)

	case Quotient:
		if b == 0 || a == math.MinInt64 && b == -1 {
			return 0, false
		}
		return a / b, true

	default:
		if b == 0 {
			return 0, false
		}
		return a % b, true
	}
}

func (o Arithmetic) known() bool {
	switch o {
	case Sum, Difference, Product, Quotient, Remainder:
		return true
	}
	return false
}

func (o Reducer) known() bool {
	switch o {
	case Count, Total, Least, Greatest:
		return true
	}
	return false
}

// reduce computes over the values of a group, which are there several times. The result
// does not depend on their order, even when a part of the total is beyond 64 bits.
func (o Reducer) reduce(values iter.Seq2[Value, int64]) (result Value, ok bool) {
	var total big.Int
	for v, times := range values {
		switch o {
		case Total:
			if v.kind != NumberKind {
				return Value{}, false
			}
			part := big.NewInt(v.number)
			total.Add(&total, part.Mul(part, big.NewInt(times)))

		case Count:
			total.Add(&total, big.NewInt(times))

		case Least:
			if !ok || v.Compare(result) < 0 {
				result = v
			}

		default:
			if !ok || v.Compare(result) > 0 {
				result = v
			}
		}
		ok = true
	}
	if o == Total || o == Count {
		return Number(total.Int64()), ok && total.IsInt64()
	}
	return
}
