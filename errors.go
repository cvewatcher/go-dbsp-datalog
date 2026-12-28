package datalog

import "errors"

var (
	// ErrProgram is returned for a program that has no clear meaning, or whose
	// meaning the engine would not respect.
	ErrProgram = errors.New("invalid program")

	// ErrLimit is returned for a program with too many arguments or variables.
	ErrLimit = errors.New("program too wide")

	// ErrFact is returned for a fact that the program does not expect.
	ErrFact = errors.New("invalid fact")
)
