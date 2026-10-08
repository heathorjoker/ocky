# ocky

A database built from scratch, brick by brick, for learning.

**Study notes:** [docs/](docs/README.md) explains every concept, design choice and question, brick by brick.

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

The database file starts with an 8-byte header, followed by records:

```
file header:  ┌────────┬─────────┐
              │ "OCKY" │ version │   magic bytes + format version (1)
              │   4B   │   4B    │
              └────────┴─────────┘

record:       ┌───────┬────┬─────────┬─────────┬─────┬───────┐
              │ crc32 │ op │ key len │ val len │ key │ value │
              │  4B   │ 1B │   4B    │   4B    │ N B │  M B  │
              └───────┴────┴─────────┴─────────┴─────┴───────┘
                      └──── CRC32-C covers all of this ─────┘
op: 1 = set, 2 = delete. Numbers are big-endian.
```

The file is never edited in place, only appended to (and fsynced).
On startup the file is replayed from the beginning to rebuild an in-memory
map, which serves all reads. Inspect a file with `xxd ocky.db`.

## Crash safety

Every record carries a CRC32-C checksum, so damaged bytes are detected
instead of being silently loaded. On startup:

| What replay finds | Action |
|---|---|
| Torn or damaged **last** record (e.g. crash mid-write) | Cut it off, warn, start normally |
| Damaged record with more data after it | Refuse to open, report the byte offset |
| Wrong magic bytes or unknown format version | Refuse to open |

Files written before brick 3 (no header, no checksums) are not readable.

## Test

```sh
go test -race ./...
```

## Bricks

- [x] 1. In-memory key-value store + shell
- [x] 2. Persistence (append-only log)
- [x] 3. Crash safety (checksums, recovery)
- [ ] 4. Pages (fixed-size disk blocks)
- [ ] 5. B+ tree on pages
- [ ] 6. Buffer pool
- [ ] 7. Transactions
- [ ] 8. Query language
- [ ] 9. TCP client/server
