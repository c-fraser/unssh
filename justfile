version := `grep '^var version' main.go | cut -d '"' -f2`
source := `find . -type f -name '*.go' | tr '\n' ' '`

# print the version of the project
version:
    @echo '{{ version }}'

# remove build related files
clean:
    go clean
    rm -rf ./dist ./out

# upgrade the project dependencies and tools
upgrade:
    go get -u ./...
    go get -u tool
    go mod tidy
    nix run nixpkgs#nix-update -- --flake --version=skip default

# format the project source files
format:
    go tool addlicense -c 'c-fraser' -l apache -y '2026' {{ source }}
    go tool golines -m 100 -w {{ source }}
    go tool goimports -w {{ source }}
    go tool gofumpt -w {{ source }}

# run go vet and staticcheck on the source files
lint:
    go vet ./...
    go tool staticcheck ./...

# run the unit tests
test:
    go test ./...

# build the application
build: lint test
    go build -o ./out/unssh .

# release a version of the project
release: clean lint
    goreleaser check
    @test -n "$GITHUB_TOKEN" || (echo 'GITHUB_TOKEN is not set' >&2; exit 1)
    git tag -a 'v{{ version }}' -m 'Release v{{ version }}'
    git push origin 'v{{ version }}'
    goreleaser release --clean
