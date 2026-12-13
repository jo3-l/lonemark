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

# Run the working tree against ./dev-home, never your real ~/.lonemark.
dev *args:
    go run ./cmd/lonemark serve -home ./dev-home -addr 127.0.0.1:8342 {{ args }}

# Update the built-in copy of typst-common from a checkout.
sync-typst-common from="../typst-common":
    cd {{ from }} && cp LICENSE.md assignment-template.typ base-style.typ deps.typ prelude.typ proof-env.typ {{ justfile_directory() }}/internal/assignmenttypst/typst-common/
