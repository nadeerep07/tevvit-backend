# Go Backend Engineering Standards (`backend/`)

1. **Idiomatic Go**: Prefer the Go standard library (`net/http`, `log/slog`, `errors`, `context`, `testing`) before adding third-party packages. Do not import Java/C# enterprise patterns (no generic `BaseRepository<T>`, no global DI containers).
2. **Small Consumer-Side Interfaces**: Define interfaces in the package that consumes them, only when multiple implementations or test fakes provide real value.
3. **Constructor Injection**: Wire dependencies explicitly in `cmd/api/main.go` and `cmd/worker/main.go`.
4. **Layering Inside Modules (`backend/internal/modules/<name>/`)**:
   - Complex modules: `domain/`, `application/`, `infrastructure/`, `transport/`.
   - Simple modules (`health`, `appconfig`): flat package files.
   - Domain packages must **never** import `net/http`, `pgx`, `aws-sdk-go`, or Meta API DTOs.
5. **Tenant DB Safety**: Tenant repositories accept a `*tenant.Runner` / `pgx.Tx` scoped via `tenant.WithTenantTx`, **never** a raw `*pgxpool.Pool`.
6. **HTTP Handlers**: Keep handlers thin — parse/validate request, call one application use case, map domain error to standard OpenAPI error envelope, write JSON.
7. **Quality Gates**: Every PR must pass `gofmt`, `go vet ./...`, `go test -race ./...`, `golangci-lint`, and `govulncheck`.
