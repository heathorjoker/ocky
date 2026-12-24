# ocky

A database built from scratch, brick by brick, for learning.

## [📖 Read the study notes](https://heathorjoker.github.io/ocky/)

Every concept, design choice and question, brick by brick, with diagrams and
interactive playgrounds. The same notes as plain Markdown are in [docs/](docs/README.md).

## Run

```sh
go run ./cmd/ocky                          # uses ./ocky-tree.db
go run ./cmd/ocky -db my.db                # or pick a file
go run ./cmd/ocky -serve :7070             # let clients in over TCP
go run ./cmd/ocky -connect localhost:7070  # a shell on that server
```

```
ocky — ocky-tree.db — type HELP for the language
ocky> set name alice; set city 'new york'
OK
OK
ocky> scan
city = new york
name = alice
ocky> begin; set name bob; get name
OK
OK
bob
ocky*> rollback
OK
ocky> exit
```

Every change is saved (through the write-ahead log) before it says `OK`.

The language: `SET key value`, `GET key`, `DEL key`,
`KEYS|SCAN [FROM a] [TO b] [LIMIT n]`, `COUNT [FROM a] [TO b]`, `BEGIN`,
`COMMIT`, `ROLLBACK`, `STATS`, `HELP`, `EXIT`. Keywords may be lower case;
quote text with spaces; separate statements with `;`.

## How it stores data

All data is in a B+ tree inside one file. Nothing is loaded at startup: each
command reads only the pages it needs.

- `pager/`: the file is an array of 4 KB pages. Page N is at byte N × 4096;
  page 0 is a header (`OCKYPAGE`, version, page size, root page); every page
  ends with a CRC32-C.
- `page/`: a slotted page fits variable-size records into one page and
  numbers them.
- `btree/`: each tree node is one page. Leaves hold the records in key order
  and link to the next leaf; the nodes above them say where to go.
- `wal/`: the write-ahead log, repair at start, and checkpoints.
- `pool/`: the buffer pool, 256 pages kept in RAM.
- `query/`: the query language: lexer, parser and executor.
- `server/`: the TCP server, its text protocol, and the client.
- `store/`: `TreeStore` puts a lock around the tree and sends every change
  through the log.

A key and its value together can be about 1,000 bytes.

## Crash safety

- **Every page has a checksum**, so damaged bytes are reported, not used.
- **If the program is killed**, every change that was answered with `OK` is
  still there.
- **A power cut loses at most the change that was running**, and never leaves
  half of one. Every change goes to a write-ahead log (`ocky-tree.db-wal`)
  first; at the next start, ocky repairs the database from it.

Files written by the log of bricks 2 and 3 (`store/log.go`) cannot be opened
by the program any more.

## Inside a page

```
┌────────┬──────────────────┬─────── free ───────┬──────────┬──────────┐
│ header │ slot0 slot1 ...→ │                    │ ←record1 │ record0  │
└────────┴──────────────────┴────────────────────┴──────────┴──────────┘
 numSlots, freeEnd   (offset, length) each        records grow from the end
```

Look inside a page file with `ockypage` (it cannot show tree nodes yet, only
plain slotted pages like those of its own demo file):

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
- [x] 5. B+ tree on pages
- [x] 6. Write-ahead log
- [x] 7. Buffer pool
- [x] 8. Transactions
- [x] 9. Query language
- [x] 10. TCP client/server
