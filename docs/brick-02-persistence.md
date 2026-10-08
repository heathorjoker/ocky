# Brick 2: Persistence with an append-only log

**Branch:** `Brick2` · **Code:** `store/log.go`, `store/store.go`

## The idea

Every change is **appended to the end of a file**. The file is never edited,
never rewritten:

```
set name alice
set city paris
set name bob        ← overwrite? just append again
del city            ← delete? append a "delete" record
```

On startup, read the file from top to bottom and redo each change on an
empty map (**replay**). The result is the same state as before the program
quit.

Why append-only?

- **Fast.** Writing at the end of a file is the cheapest disk operation; no
  seeking around.
- **Safe.** Old data is never overwritten, so a crash can only damage the
  last, half-written record.
- **Downside:** the file grows forever, because overwrites keep old copies.

The map stays the fast read path (`Get` never touches disk). The file is the
durable copy.

## Choosing a record format

**Option A: text lines** (`set name alice\n`). Easy to read, but breaks:

- A value containing a newline splits into two lines on replay.
- `set my key value`: is the key `my` or `my key`?

**Option B: binary with length prefixes.** Chosen. Every record says up
front how long each part is:

```
┌────┬─────────┬─────────┬─────┬───────┐
│ op │ key len │ val len │ key │ value │
│ 1B │   4B    │   4B    │ N B │  M B  │
└────┴─────────┴─────────┴─────┴───────┘
op: 1 = set, 2 = delete
```

Reading back: read the fixed header, learn the lengths, read exactly that
many bytes; the next record starts right after. The reader never searches
for anything, it just counts. Length prefixes are used everywhere: network
protocols, Postgres, Kafka, Bitcask.

(Brick 3 later added a CRC in front of every record and a file header.)

### No separators between records

Records sit back to back. The line breaks in `xxd` output are just display
(16 bytes per row). A newline separator would be impossible anyway: in binary
formats **any byte value can appear anywhere**. A value of length 10 is
stored as `00 00 00 0a`, and `0a` *is* the newline byte.

### Big-endian

`binary.BigEndian.PutUint32` writes a number as 4 bytes, most significant
first, so 5 becomes `00 00 00 05` and reads naturally in a hex dump. (Your
CPU stores numbers little-endian internally; either works as long as writer
and reader agree.)

### Why `uint32`, not `int32`

- A length can never be negative. `uint32` covers 0 to ~4 GB; `int32` wastes
  half its range on negatives (max ~2 GB). Every `uint32` bit pattern is a
  valid length.
- Bytes on disk have no sign. Go's `binary.BigEndian` only offers unsigned
  `PutUint16/32/64`.

### Why `PutUint32` at all

A file holds only bytes, so the number must be turned into bytes with three
things pinned down:

- **How many bytes:** Go's `int` is 8 bytes on 64-bit machines, 4 on some
  32-bit ones. A file must be readable everywhere, so the size is fixed: 4.
- **What order:** big-endian, matched by `BigEndian.Uint32` on read.
- **Where:** `PutUint32(buf[1:5], ...)` writes into an exact slot.

`len(key)` is an `int`, so the code converts with `uint32(len(key))`. A key
over 4 GB would silently wrap around, so `append` enforces size limits
(64 KiB keys, 64 MiB values).

## Writing: `O_APPEND` and `fsync`

`openLog` opens the file with:

- `O_CREATE`: create it if missing.
- `O_RDWR`: read and write.
- `O_APPEND`: the OS forces every write to the end of the file, so
  overwriting old data by accident is impossible.

`append` does `Write` then `Sync`:

- `Write` only hands bytes to the operating system, which may keep them in
  RAM for seconds. A power cut in that window loses them.
- `Sync` (the `fsync` system call) waits until the bytes are physically on
  disk.
- Cost: `Sync` takes ~0.1–10 ms vs nanoseconds for a map write. Real
  databases batch many writes into one sync (**group commit**). ocky syncs
  every write: correct first, fast later.

### Log first, then map

`Set` and `Delete` write the log record first and update the map only if
that succeeded. If the log write fails, memory never claims something the
disk does not have. This is the **write-ahead rule**, practiced early.

Side effect: `Set` now holds the global lock while waiting for `fsync`, so
the cost of the global lock (brick 1) becomes real.

## Reading: replay

`replay(path)` opens the file, decodes records one at a time with
`decodeRecord`, and applies each to a fresh map.

### Why `replay` is a function, not a method of `appendLog`

- It needs nothing from `appendLog`, only a path. Go convention: no
  receiver needed, use a plain function.
- Startup order: replay happens **before** the writer exists (and brick 3
  may truncate a damaged tail in between).
- Reader and writer stay separate; `decodeRecord` takes any `io.Reader`,
  which makes it easy to test.

Downside: the file is opened twice at startup. Making it a method would also
have worked.

### `bufio` and `io.ReadFull` solve different problems

| | Solves | Kind |
|---|---|---|
| `bufio.Reader` | too many system calls | speed |
| `io.ReadFull` | getting fewer bytes than asked for | correctness |

- **`bufio`** fetches 4 KB per system call and serves small reads from
  memory. ~186 records of 22 bytes per system call, not one call per record.
- **`Read` may legally return fewer bytes than asked**, even from `bufio`:
  if 6 bytes are left in its buffer and you ask for 13, you get 6 with no
  error. `io.ReadFull` loops until the buffer is completely full.
- `ReadFull` also distinguishes how data ran out: `io.EOF` (zero bytes:
  clean end) vs `io.ErrUnexpectedEOF` (some bytes, then nothing: a **torn
  record**).

### Why not read the whole file at once?

The log grows forever. A million overwrites of one counter is ~25 MB of file
for one tiny live value. With `os.ReadFile`, peak memory is the whole file
plus the map; with streaming it is 4 KB plus the map. **Streaming memory
depends on the live data, not the file size.** It is not slower either: the
OS prefetches sequential reads (readahead), and system calls are cheap
compared with decoding.

A bigger buffer (`bufio.NewReaderSize(f, 1<<20)`) would cut system calls
further; measure before optimizing. LMDB and BoltDB use **mmap** instead:
the OS maps the file into memory and loads pages on demand.

### `io.EOF` is an error value, but not a failure

Go has no exceptions and no special "end" signal, so readers return
`(n, err)`, and end-of-file travels through the error slot as the shared
value `io.EOF`. Check it first and treat it as "done":

```go
if err == io.EOF { return data, nil }   // clean end
if err != nil   { return ..., err }     // real problem
```

Java returns `-1`, Python returns `b""`, Go returns `io.EOF`. By convention
`io.EOF` is never wrapped, so `==` works (elsewhere use `errors.Is`).

## Log-structured vs update-in-place

Two answers to "where does a value live on disk?":

- **Update-in-place (B+ tree style):** every key has a home location;
  changes overwrite it.
- **Log-structured:** keys have no home; every change goes at the end, old
  values become garbage, and an index remembers where the newest one is.

ocky after brick 2 is **log-structured**: on disk there is only the log. The
map is not a second store, it is a **disposable index** rebuilt from the log.
Test to classify a design: delete each piece and ask "is data lost?".
Deleting ocky's map loses nothing; deleting the log loses everything, so the
log is the source of truth.

The term comes from the 1991 paper *The Design and Implementation of a
Log-Structured File System* (Rosenblum and Ousterhout). LSM trees
(Log-Structured Merge) and Bitcask use the same idea. Bitcask's map stores
file offsets instead of values, so data can be bigger than RAM.

## Append-only log vs WAL

- **Append-only log** describes a shape: a file you only add to the end of.
- **WAL (write-ahead log)** describes a role: a log written *ahead of* the
  real data structure. Change goes to the WAL first (cheap, sequential),
  then the real pages are updated lazily. After a crash, the WAL is replayed
  onto the pages. After a **checkpoint**, the old WAL is deleted.

In a WAL design the log is temporary and the pages are the truth. In ocky
today the log *is* the truth. Once pages and the B+ tree exist (bricks 4–5),
the same log becomes the WAL.

## B+ trees vs LSM trees

**B+ trees (read-optimized):** MySQL InnoDB, SQLite, Postgres indexes,
Oracle, SQL Server, BoltDB, LMDB. One node fills one disk page and holds
hundreds of keys, so the tree is very wide and shallow: 3–4 levels hold
billions of rows. Values live only in leaves, and leaves are linked, so
range scans walk sideways.

**LSM trees (write-optimized):** RocksDB, LevelDB, Cassandra, ScyllaDB,
CockroachDB, TiKV, HBase. Writes go to an in-memory sorted buffer plus a log,
are flushed as immutable sorted files, and merged in the background. Very
fast writes; reads may check several files (bloom filters help).

Both families also keep a WAL.

## Experiments

Inspect and hand-edit the file:

```sh
xxd ocky.db > ocky.hex      # edit hex digits (middle columns only)
xxd -r ocky.hex > ocky.db
go run ./cmd/ocky
```

What brick 2 did with damage (and why brick 3 exists):

| Edit | Brick 2 result |
|---|---|
| Change a letter in a value | Loaded silently with the wrong value |
| Op byte → `07` | Refused, but only by luck |
| Key length `04` → `05` | Following records misread |
| Chop the last bytes | Refused to start at all |
