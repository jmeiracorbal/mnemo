# Testing strategy

Test the behavior at the boundary that owns it. A repeated operation is useful across layers only when each test asserts a distinct guarantee.

| Level | Verify |
|---|---|
| Domain unit tests | Normalization, parsing and validation |
| Store integration | Real SQLite, sqlc, constraints, FTS, migrations and rollback |
| Protocol integration | Public contracts, typed errors, project scope and durable replay |
| Controller integration | Real JetStream delivery, ACK, duplicate handling and recovery |
| Native service integration | Real systemd/launchd update and rollback |

Store tests are organized by domain with shared fixtures in `test_helpers_test.go`. Use a table-driven test for equivalent cases when it improves clarity. Do not preserve tests for retired compatibility paths, mock hooks that no longer intercept production code, or assertions whose sole purpose is a coverage percentage.


```bash
go test ./...
go test -race ./...
go build ./...
git diff --check
```


For query changes, regenerate and verify sqlc. CI also runs vulnerability scanning, lint, structured observation benchmarks, installer rollback tests and real native-service tests on Linux/macOS. Race and generation checks run on Ubuntu. A green test suite is not proof of a real deployment; describe exactly what was verified.

See [CONTRIBUTING.md](https://github.com/jmeiracorbal/mnemo/blob/main/CONTRIBUTING.md) and [Architectural invariants](Architectural-Invariants).
