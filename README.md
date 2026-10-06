# ocky

A database built from scratch, brick by brick, for learning.

## Run

```sh
go run ./cmd/ocky              # uses ./ocky.db
go run ./cmd/ocky -db my.db    # or pick a file
```

```
ocky — ocky.db, 0 keys loaded — type 'help' for commands
ocky> set name alice
OK
ocky> get name
alice
ocky> keys
name
ocky> exit
```

Data is saved to the file on every write and reloaded on the next start.

Commands: `set <key> <value>`, `get <key>`, `del <key>`, `count`, `keys`, `help`, `exit`.

## How it stores data

Every change is appended to the database file as a binary record:

```
┌────┬─────────┬─────────┬─────┬───────┐
│ op │ key len │ val len │ key │ value │
│ 1B │   4B    │   4B    │ N B │  M B  │
└────┴─────────┴─────────┴─────┴───────┘
op: 1 = set, 2 = delete. Lengths are big-endian.
```

The file is never edited in place, only appended to (and fsynced).
On startup the file is replayed from the beginning to rebuild an in-memory
map, which serves all reads. Inspect a file with `xxd ocky.db`.

## Test

```sh
go test -race ./...
```

## Bricks

- [x] 1. In-memory key-value store + shell
- [x] 2. Persistence (append-only log)
- [ ] 3. Crash safety (checksums, recovery)
- [ ] 4. Pages (fixed-size disk blocks)
- [ ] 5. B+ tree on pages
- [ ] 6. Buffer pool
- [ ] 7. Transactions
- [ ] 8. Query language
- [ ] 9. TCP client/server
