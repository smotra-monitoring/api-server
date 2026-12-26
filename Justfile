set shell := ["bash", "-eu", "-o", "pipefail", "-c"]
# Avoid WSL's System32\bash.exe, which has no access to Windows tools.
set windows-shell := ["C:/Program Files/Git/bin/bash.exe", "-eu", "-o", "pipefail", "-c"]

# Variables
binary_name := "api-server"
binary_path := "bin/" + binary_name
main_path   := "cmd/api-server/main.go"
config_file := "configs/dev.yaml"
dev_version := "0.0.0"

# Run all build steps
all: clean generate-oapi generate-sqlc fmt lint test build

# Display available commands
help:
    @just --list

# Build the server binary
build version=dev_version:
    @echo "Building {{binary_name}}..."
    mkdir -p bin
    GOAMD64=v2 CGO_ENABLED=1 CGO_CFLAGS="-march=x86-64-v2" CFLAGS="-march=x86-64-v2" \
    go build -ldflags "-X main.appVersion={{version}}" -o {{binary_path}} {{main_path}}
    @echo "Binary built: {{binary_path}}"

# Build a static release binary without CGO and SQLite (PostgreSQL only)
build-release version=dev_version:
    @echo "Building {{binary_name}} (release, no CGO, no SQLite)..."
    mkdir -p bin
    GOAMD64=v2 CGO_ENABLED=0 go build -trimpath -tags nosqlite \
    -ldflags "-s -w -X main.appVersion={{version}}" -o {{binary_path}} {{main_path}}
    @echo "Binary built: {{binary_path}}"

# Run the server (development mode)
run config=config_file:
    @echo "Running server with {{config}}..."
    go run {{main_path}} -c {{config}}

# Run all tests (unit + integration)
test:
    @echo "Running all tests..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -v ./...

test-race:
    @echo "Running tests with race detection..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -race -v ./...

# Run unit tests only
test-unit:
    @echo "Running unit tests..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -v -short ./...

# Run integration tests only
test-integration:
    @echo "Running integration tests..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -v -tags=integration ./...

# Run tests with coverage report
test-coverage:
    @echo "Running tests with coverage..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -coverprofile=coverage.out ./...
    go tool cover -html=coverage.out -o coverage.html
    @echo "Coverage report generated: coverage.html"

# Run unit tests with coverage
test-coverage-unit:
    @echo "Running unit tests with coverage..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -short -coverprofile=coverage.out ./...
    go tool cover -html=coverage.out -o coverage.html
    @echo "Unit test coverage report generated: coverage.html"

# Run integration tests with coverage
test-coverage-integration:
    @echo "Running integration tests with coverage..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -tags=integration -coverprofile=coverage-integration.out ./...
    go tool cover -html=coverage-integration.out -o coverage-integration.html
    @echo "Integration test coverage report generated: coverage-integration.html"

# Run tests with verbose output
test-verbose:
    @echo "Running tests with verbose output..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -v -cover ./...

# Run tests in watch mode (requires gotestsum)
test-watch:
    @if command -v gotestsum > /dev/null; then \
        gotestsum --watch -- -v ./...; \
    else \
        echo "gotestsum not found. Install it with: go install gotest.tools/gotestsum@latest"; \
    fi

test-benchmark:
    @echo "Running benchmarks..."
    TEST_DATABASE_URL=postgres://app_user:app_password@localhost:5432/app_db?sslmode=disable go test -bench=. -benchmem ./...

# DB operations
init-db:
    @echo "Initializing database..."
    migrate -source file://data/db/dev/migrations -database sqlite3://data/smotra.db up
    @echo "Database initialized"

# Clean build artifacts
clean:
    @echo "Cleaning..."
    rm -rf bin/
    rm -f coverage.out coverage.html
    rm -f {{binary_name}}
    @echo "Clean complete"

# Generate code from OpenAPI spec
generate-oapi:
    @echo "Generating API code from OpenAPI spec..."
    oapi-codegen -config=api/oapi-codegen-health.yaml api/openapi/api/spec.yaml
    oapi-codegen -config=api/oapi-codegen-v1.yaml api/openapi/api/spec.yaml
    @echo "Code generation complete"

# Generate database code from SQL queries using sqlc
generate-sqlc:
    @echo "Generating database code from SQL queries..."
    sqlc generate -f data/db/prod/sqlc/sqlc.yaml
    @echo "sqlc code generation complete"

# Format Go code
fmt:
    @echo "Formatting code..."
    go fmt ./...
    @echo "Formatting complete"

# Run linters
lint:
    @echo "Running linters..."
    go vet ./...
    @echo "Linting complete"

# Tidy Go modules
tidy:
    @echo "Tidying modules..."
    go mod tidy
    @echo "Modules tidied"

# Install required tools
install-tools:
    @echo "Installing tools..."
    go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest
    go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
    @echo "Tools installed"

# Run in development mode with auto-reload (requires air)
dev:
    @if command -v air > /dev/null; then \
        air; \
    else \
        echo "air not found. Install it with: go install github.com/cosmtrek/air@latest"; \
        echo "Falling back to regular run..."; \
        just run; \
    fi

# Build Docker image
docker-build version=dev_version:
    @echo "Building Docker image..."
    docker build -t api-server:{{version}} .
    @echo "Docker image built: api-server:{{version}}"

# Run Docker container
docker-run version=dev_version:
    @echo "Running Docker container..."
    docker run -p 8080:8080 --env-file .env api-server:{{version}}