Integration tests against real Postgres and Redis (dispatch races, late
accepts, duplicates) are in `internal/pgstore`. Races between two different actions (accept
against cancel, expiry or pickup, and so on) are in `race_test.go`.
They wipe the servers:

    TEST_DATABASE_URL=postgres://... TEST_REDIS_ADDR=localhost:6379 go test ./internal/pgstore/

For end-to-end load, use `cmd/simulator` and then `scripts/verify.sql`.
