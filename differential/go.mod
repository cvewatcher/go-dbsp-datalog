module github.com/cvewatcher/go-dbsp-datalog/differential

go 1.26.0

require (
	codeberg.org/TauCeti/mangle-go v0.7.1-0.20261222004754-69f721b48b17
	github.com/cvewatcher/go-dbsp-datalog v0.0.0
	github.com/pandatix/go-abnf v0.6.0
	github.com/stretchr/testify v1.12.1
)

require (
	bitbucket.org/creachadair/stringset v0.0.14 // indirect
	github.com/antlr4-go/antlr/v4 v4.13.1 // indirect
	github.com/cvewatcher/go-dbsp v0.0.0 // indirect
	github.com/klauspost/compress v1.20.2 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/exp v0.0.0-20260611194520-c48552f49976 // indirect
)

replace (
	github.com/cvewatcher/go-dbsp => ../../go-dbsp
	github.com/cvewatcher/go-dbsp-datalog => ../
)
