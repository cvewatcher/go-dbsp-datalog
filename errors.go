package datalog

import "errors"

var (
	// ErrProgram is returned for a program that has no clear meaning, or whose
	// meaning the engine would not respect.
	ErrProgram = errors.New("invalid program")

	// ErrSyntax is returned for a text that does not follow Grammar.
	ErrSyntax = errors.New("invalid syntax")

	// ErrLimit is returned for a program with too many arguments or variables.
	ErrLimit = errors.New("program too wide")

	// ErrFact is returned for a fact that the program does not expect.
	ErrFact = errors.New("invalid fact")
)
