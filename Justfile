# List the recipes.
default:
    @just --list

# Build ./lonemark.
build:
    go build -o lonemark ./cmd/lonemark

# Vet and test everything.
test:
    go vet ./...
    go test ./...

# Run the development lonemark command against ./dev-home.
dev *args:
    go run ./cmd/lonemark serve -home ./dev-home -addr 127.0.0.1:8342 {{ args }}

# Run lonemark-bench, e.g. just bench grade -model opus-5.5 benchmark/assignments/pmath348-a8.toml
[positional-arguments]
bench *args:
    @go run ./cmd/lonemark-bench "$@"

# Grade the whole benchmark 3 times with a model, for up to $6. Add -baseline <run> to compare, or -dry-run.
[positional-arguments]
bench-all model *args:
    @go run ./cmd/lonemark-bench run -trials 3 -max-spend 6 -parallel 8 -model "$@"

# Update the built-in copy of typst-common from a checkout.
sync-typst-common from="../typst-common":
    cd {{ from }} && cp LICENSE.md assignment-template.typ base-style.typ deps.typ prelude.typ proof-env.typ {{ justfile_directory() }}/internal/assignmenttypst/typst-common/
