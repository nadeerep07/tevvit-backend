---
trigger: model_decision
description: Apply idiomatic Go backend standards whenever editing files under tevvit-backend/.
---

# Tevvit Go Backend Standards Rule
- Follow `docs/engineering/GO_STANDARDS.md`: idiomatic Go, stdlib-first, small consumer-side interfaces, constructor DI in `cmd/*/main.go`.
- Domain packages (`internal/modules/*/domain`) must never import `net/http`, `pgx`, AWS SDK, or Meta API types.
- Keep HTTP handlers thin; enforce explicit transaction boundaries in application use cases.
- Verify changes with `gofmt`, `go vet ./...`, and `go test -race ./...`.
