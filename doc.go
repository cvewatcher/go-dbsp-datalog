// Compiles Datalog rules into a circuit of go-dbsp, which keeps their conclusions
// right while facts evolve.
//
// A Program is rules and the predicates whose facts are given. Compile checks it
// and returns an Engine: give it facts, call Step, and read which conclusions
// appeared or left.
//
// The conclusions are those of the perfect model of the program, i.e. what a
// stratified Datalog program means. Rules have no function that makes new values,
// so that the conclusions are always in finite number.
//
// Package mangle reads programs from text.
package datalog
