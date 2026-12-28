FROM gcr.io/oss-fuzz-base/base-builder-go@sha256:8c2efe0626c46a094ff31a9f2764e535dd0e46c7c7e1243ec120ed1cd62b235a
RUN go install github.com/AdamKorcz/go-118-fuzz-build@2b5cbb29f3e2e08ef2032ac4dc88a40a3a1e9e5f
# What was checked out, for a pull request to be fuzzed and not the main branch
COPY . $SRC/go-dbsp-datalog
COPY .clusterfuzzlite/build.sh $SRC/
WORKDIR $SRC/go-dbsp-datalog
