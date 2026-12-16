# Brick 3: Crash safety

**Branch:** `Brick3` · **Code:** `store/log.go`, `store/store.go`

## The problems from brick 2

1. **Silent corruption:** changing `alice` to `Alice` in the file loaded
   fine, with wrong data.
2. **Lockout:** a torn tail or bad byte meant the database refused to start,
   making all data unreachable.

## Checksums

When writing, compute a small number from the record's bytes and store it
with the record. When reading, recompute it; if it differs, the bytes
changed.

**Why not just add up the bytes?** Simple sums miss swapped bytes and
changes that cancel out (+1 here, −1 there).

**CRC32 (Cyclic Redundancy Check):**

- 4 bytes.
- Catches every single flipped bit and every error burst up to 32 bits; for
  random damage it misses about 1 in 4 billion.
- Very fast; modern CPUs have an instruction for it.
- Used in ZIP, Ethernet, PNG, LevelDB, RocksDB, the Postgres WAL.

ocky uses the **Castagnoli** variant (**CRC32-C**), which has hardware
support, via Go's `hash/crc32`.

**Limit:** a CRC detects accidents, not attackers. Anyone editing the file
can recompute it. Tamper-proofing needs cryptographic hashes.

### Record format v1

```
┌───────┬────┬─────────┬─────────┬─────┬───────┐
│ crc32 │ op │ key len │ val len │ key │ value │
│  4B   │ 1B │   4B    │   4B    │ N B │  M B  │
└───────┴────┴─────────┴─────────┴─────┴───────┘
        └──── CRC32-C covers all of this ─────┘
```

The CRC covers the lengths too: a corrupt length is the most dangerous kind
of damage.

`encodeRecord` computes the CRC **last**, once every byte it protects is in
place.

### Order of checks in `decodeRecord`

1. Read the 13-byte header.
2. **Size limits first.** The CRC cannot be verified without reading the
   body, and the body cannot be read without trusting the lengths. The limit
   check is a safety net against allocating gigabytes.
3. Read the body.
4. **Verify the CRC.** Mismatch → `errChecksum`.
5. **Only then trust the op.** A valid CRC with an unknown op means a bug
   or newer format, not disk damage (`errUnknownOp`).

### Streaming CRC: `crc32.Update`

In `decodeRecord` the header and body live in two separate buffers. Instead
of copying them into one (which would double memory for a 64 MB value), the
CRC is fed piece by piece:

```go
crc := crc32.Update(0, crcTable, hdr[4:])  // header → running state
crc = crc32.Update(crc, crcTable, body)     // continue with the body
```

CRC is a streaming calculation with a 32-bit running state:
`Checksum(a + b) == Update(Update(0, a), b)`. Like adding up a long receipt
page by page, carrying the subtotal. `crc32.Checksum(data, t)` is literally
`crc32.Update(0, t, data)`. SHA-256 and other hashes work the same way
(`h.Write(a); h.Write(b)`).

## File header: magic bytes and version

```
┌────────┬─────────┐
│ "OCKY" │ version │   then records...
│   4B   │   4B    │
└────────┴─────────┘
```

- **Magic bytes:** opening a random file by mistake is rejected immediately.
  PNG files start with `\x89PNG`, SQLite files with `SQLite format 3`.
- **Version:** when the layout changes, bump it. Readers can then give a
  clear error instead of misreading. Brick 2 files (no header, no CRC) are
  rejected as "not an ocky database file"; a real database would migrate.

`openLog` writes the header when it creates an empty file. `replay` checks
it before reading records; an empty file is an empty database, a partial
header is a torn write.

## Recovery policy

Key insight: **a crash can only damage the last write**, because everything
earlier was already fsynced. Bad bytes at the end mean a crash; bad bytes in
the middle mean the disk itself is damaged.

| What replay finds | Action |
|---|---|
| Torn or damaged **last** record | Truncate to the last good record, warn, start |
| Bad record **with data after it** | Refuse to open, report byte offset |
| Valid CRC but unknown op | Refuse (newer or buggy writer) |
| Wrong magic or unknown version | Refuse |

### How it is built

- `decodeRecord` returns each record's **declared size**, even when bad, so
  we know where a bad record claims to end.
- `corruptionError` is a **custom error type**, a struct carrying facts:
  start offset, declared end, file size, cause. `atTail()` is
  `end >= fileSize`. `Unwrap()` lets `errors.Is(err, errChecksum)` see the
  cause.
- `replay` returns `goodEnd`, the offset just past the last valid record.
  It reports, it never modifies the file.
- `Open` decides. It extracts the details with `errors.As` ("is there a
  `*corruptionError` in this error chain? give it to me"). That avoids
  parsing error message text.
- `RecoveryReport` is exported; the shell prints it. Libraries report,
  programs decide what to show.

### Why replay returns partial data, and why Open (usually) drops it

`replay` returns everything rebuilt before the bad record. For a torn tail,
that partial map *is* the recovered database. For mid-file corruption, Open
throws it away and returns no Store at all.

Why not start with the records before a mid-file bad record? That state is
not wrong, it is **old**: consistent but stale. Opening it for writes would
append new records after the newer (unreplayed) ones, mixing histories that
never existed together.

### Why not skip a bad record in the middle?

- **Case A, lengths intact:** we know where the next record starts, so
  skipping is technically easy. But replay is a story where every record
  depends on earlier ones. Skipping a `del city` resurrects `city`; skipping
  an overwrite reverts the value. The result is wrong but valid-looking:
  worse than refusing.
- **Case B, length damaged:** we do not know where the next record starts.
  We would have to scan byte by byte for a matching CRC. LevelDB limits this
  by writing the log in fixed 32 KB blocks.

Real databases separate the jobs: **strict normal startup**, plus a
**separate repair tool** a human runs deliberately (SQLite `.recover`,
Postgres `pg_resetwal`, `fsck`).

### Why truncate the tail instead of just ignoring it

If the garbage stays on disk and new records are appended after it, the
garbage ends up **in the middle**, and the next Open refuses to start.
Truncating (then fsyncing the new length) makes the file safe to append to
again.

Why not overwrite from the bad position instead of truncating?

1. `O_APPEND` forces writes to the end; we would have to track offsets
   ourselves and lose that safety.
2. A shorter new record leaves leftover garbage after it; the file end no
   longer means the data end.
3. Leftovers might even pass their CRC (in designs that reuse the file) and
   be replayed as current data.

SQLite does overwrite old WAL content, and needs **salts and chained
checksums** to make that safe. Truncating costs one system call after a
crash and keeps the rule "file size = end of valid data".

### Recovery is automatic

Every Open runs it, with no flag. A torn write means `Set` never returned OK,
so nobody was told it succeeded; dropping it breaks no promise. Postgres and
SQLite also recover automatically on startup.

Honest exception: if the disk damages the **last** record after it was
acknowledged, it looks like a crash and is dropped (with a warning). Hence
the warning says "most likely an unfinished last write".

**Known weak spot:** a corrupted length in the middle can make a record
claim to run past the end of the file, so it looks like a torn tail and gets
truncated, losing the good records after it.

## How Turso (SQLite in Rust) handles checksums

Turso has three mechanisms (`core/storage/sqlite3_ondisk.rs`,
`core/mvcc/persistent_storage/logical_log.rs`, `core/storage/checksum.rs`):

1. **SQLite-compatible WAL:** a 32-byte header (magic, version, page size,
   checkpoint seq, two salts, checksum) and frames of a 24-byte header plus a
   whole page. The algorithm is SQLite's Fibonacci-weighted sum (not CRC),
   **chained**: each frame's checksum starts from the previous frame's.
   **Salts** change each generation so stale frames are rejected. On a bad
   frame it simply stops reading. Only frames up to the last **commit
   frame** are applied.
2. **Turso's MVCC log:** CRC32-C (like ocky), chained, seeded from a salt,
   with the CRC in a **trailer** at the end plus an end magic: a complete
   trailer is evidence the record was fully written. Policy: torn tail is
   EOF; the first invalid frame is treated as the end.
3. **Optional page checksums:** XXH3-64 in the last 8 bytes of each 4 KB
   page, verified on every page read.

The real difference is policy: SQLite and Turso choose **availability**
(stop at the first bad frame and start anyway), because their WAL only holds
recent changes on top of the main database file. ocky's log is the whole
database, so it chooses **strictness**.

## Chained checksums: better or not?

Chaining (each checksum continues from the previous record's) adds **no**
power against flipped bits inside a record. It does catch records that are
valid alone but do not belong:

1. A whole record missing cleanly (lost or misdirected disk writes).
2. **Stale leftovers** when a file is reused (with a salt).
3. Reordered, duplicated or spliced records.

Costs: you cannot verify a record in isolation, and repair is harder because
everything after a break is unverifiable (unless you continue the chain from
the stored value). CPU cost is the same.

ocky never reuses its file, so the main benefit does not apply yet. Decision:
add chaining plus salts when the log becomes a WAL that is reset after
checkpoints. (Done in [brick 6](brick-06-wal.md).)

## Go notes

- `if err := f(); err != nil { ... }`: an if with an init statement; `err`
  only exists inside the block.
- `fmt.Errorf("recovering %s: %w", path, err)`: add context, keep the cause.
  `%w` (not `%v`) keeps the original reachable for `errors.Is` / `errors.As`.
- Exported errors (`ErrNotOckyFile`, `ErrUnsupportedVersion`) are for
  callers to check; internal ones (`errChecksum`, `errTornRecord`) stay
  private because the store handles them itself.

## Experiments, rerun on brick 3

Byte positions: header 0–7; `name=alice` 8–29 (CRC 8–11, op 12, key len
13–16, val len 17–20, key 21–24, value 25–29); `city=paris` 30–51.

| Experiment | Brick 3 result |
|---|---|
| `alice` → `Alice` (byte 25) | Refuses: checksum mismatch at byte 8, 22 bytes follow |
| `paris` → `pariS` (byte 51) | Recovers: drops the last record, keeps `name` |
| op byte → `07` (byte 12) | Refuses: checksum mismatch |
| key length `04` → `05` (byte 16) | Refuses: checksum mismatch |
| chop the last 3 bytes | Recovers: truncates to byte 30 |

A one-byte poke without a hex editor:

```sh
printf 'A' | dd of=ocky.db bs=1 seek=25 conv=notrunc
```
