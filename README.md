# ocky

A database built from scratch, brick by brick, for learning.

## [📖 Read the study notes](https://heathorjoker.github.io/ocky/)

Every concept, design choice and question, brick by brick, with diagrams and
interactive playgrounds. The same notes as plain Markdown are in [docs/](docs/README.md).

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

## Pages (brick 4, not used by the shell yet)

Brick 4 builds the next storage layer next to the log. The shell above
still uses the log; brick 5 switches over.

- `pager/`: the file is an array of 4 KB pages. Page N is at byte N × 4096;
  page 0 is a header (`OCKYPAGE`, version, page size); every page ends with
  a CRC32-C.
- `page/`: a slotted page fits variable-size records into one page and
  numbers them. A record's address is (page, slot).

```
┌────────┬──────────────────┬─────── free ───────┬──────────┬──────────┐
│ header │ slot0 slot1 ...→ │                    │ ←record1 │ record0  │
└────────┴──────────────────┴────────────────────┴──────────┴──────────┘
 numSlots, freeEnd   (offset, length) each        records grow from the end
```

Look inside a page file with `ockypage`:

```sh
go run ./cmd/ockypage demo demo.db   # create a sample file
go run ./cmd/ockypage demo.db        # one line per page
go run ./cmd/ockypage demo.db 2      # slots and records of page 2
go run ./cmd/ockypage repair demo.db # cut off a partial last page
```

Looking never changes the file; only `repair` does.

```
page 2 (file bytes 8192..12288)
  header:  numSlots=3  freeEnd=4062
  slots:   bytes 4..16
  gap:     bytes 16..4062 (4046 bytes)
  records: bytes 4062..4092
  free:    4056 bytes = gap 4046 + holes 10
  slot  offset  length  record
     0    4083       9  "dave=lima"
     1       -       -  (empty)
     2    4062      11  "frank=quito"
```

## Test

```sh
go test -race ./...
```

## Bricks

- [x] 1. In-memory key-value store + shell
- [x] 2. Persistence (append-only log)
- [x] 3. Crash safety (checksums, recovery)
- [x] 4. Pages (fixed-size disk blocks, slotted pages)
- [ ] 5. B+ tree on pages
- [ ] 6. Buffer pool
- [ ] 7. Transactions
- [ ] 8. Query language
- [ ] 9. TCP client/server
