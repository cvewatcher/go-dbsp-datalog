#!/bin/bash -eu

for dir in internal/oracle differential; do
	cd "$SRC/go-dbsp-datalog/$dir"
	# In this container only
	go get github.com/AdamKorcz/go-118-fuzz-build/testing@2b5cbb29f3e2e08ef2032ac4dc88a40a3a1e9e5f

	for function in $(grep -o '^func Fuzz[A-Za-z]*' fuzz_test.go | cut -d' ' -f2); do
		compile_native_go_fuzzer "github.com/cvewatcher/go-dbsp-datalog/$dir" "$function" "$function"
		# Beyond, an input is not tried: see oracle.MaxSize
		printf '[libfuzzer]\nmax_len = 610\n' > "$OUT/$function.options"
	done
done
