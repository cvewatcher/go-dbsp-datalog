FUZZ_TIME ?= 30s

SERVICES ?= 1000

.PHONY: test
test:
	go test -race -run '^(Test_U_|Example|Fuzz)' ./...

.PHONY: differential
differential:
	cd differential && go test -run '^(Test_U_|Fuzz)' ./...

# These need souffle, clingo and z3-solver, and build copies of the module in temporary directories.
.PHONY: functional
functional:
	go test -tags functional -run '^Test_F_' -timeout 30m ./internal/oracle
	cd differential && go test -tags functional -run '^Test_F_' -timeout 30m .

.PHONY: cover
cover:
	go test -run '^(Test_U_|Example|Fuzz)' -coverprofile=cover.out -coverpkg .,./mangle ./...
	go tool cover -html=cover.out -o cover.html

.PHONY: fuzz
fuzz:
	@for file in internal/oracle/fuzz_test.go differential/fuzz_test.go; do \
		for f in $$(grep -o '^func Fuzz[A-Za-z]*' $$file | cut -d' ' -f2); do \
			(cd $$(dirname $$file) && go test -run '^$$' -fuzz "^$$f$$" -fuzztime $(FUZZ_TIME) -fuzzminimizetime 5s .) || exit 1; \
		done; \
	done

.PHONY: bench
bench:
	go test -run '^$$' -bench Compile -benchmem .
	go test -run '^$$' -bench Load -benchtime 1x -services $(SERVICES) .
	go test -run '^$$' -bench Step -benchtime 500x -timeout 30m -services $(SERVICES) .

# The comparison with other engines, see benchmarks/README.md.
.PHONY: campaign
campaign:
	cd benchmarks/rust && cargo build --release --locked
	cd benchmarks && go run . -o results.txt

.PHONY: plot
plot:
	cd benchmarks && go run ./plot -o ../res results.txt

.PHONY: lint
lint:
	golangci-lint run ./...
	cd benchmarks && golangci-lint run --config ../.golangci.yaml ./...
	cd differential && golangci-lint run --config ../.golangci.yaml ./...
