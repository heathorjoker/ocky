# ocky

A database built from scratch, brick by brick, for learning.

## Run

```sh
go run ./cmd/ocky
```

```
ocky> set name ocky
OK
ocky> get name
ocky
ocky> del name
OK
ocky> get name
(nil)
```

## Test

```sh
go test -race ./...
```

## Bricks

- [x] 1. In-memory key-value store + shell
- [ ] 2. Persistence (append-only log)
- [ ] 3. Crash safety (checksums, recovery)
- [ ] 4. Compaction
- [ ] 5. Indexing (hash index, B-tree / LSM)
- [ ] 6. Pages + buffer pool
- [ ] 7. Transactions
- [ ] 8. Query language
- [ ] 9. TCP client/server
