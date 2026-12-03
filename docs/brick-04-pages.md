# Brick 4: Pages

**Branch:** `Brick4` · **Code:** `pager/pager.go` · **Status:** in progress

## Plan

1. Why pages exist ✅
2. The pager: read and write page N of a file ✅
3. Page 0, the file header page: magic, version, page size ✅
4. Page checksums ✅
5. The slotted page: fitting variable-size records into a fixed-size page
6. A page-dump tool, README, push

Brick 4 builds infrastructure **next to** the current store. The log-based
`Store` keeps working. Brick 5 builds the B+ tree on pages; after that the
store switches over and the log becomes a WAL.

## Why pages?

**Today's file** is a stream of variable-size records:

```
[hdr][rec 22B][rec 31B][rec 18B][rec 1.2KB][rec 22B]...
```

Finding record #5000 means walking past the 4999 before it. That is why
everything is replayed into a map at startup: fine while data fits in RAM,
hopeless for a 100 GB database.

**A paged file** is cut into equal-size blocks:

```
┌────────┬────────┬────────┬────────┬────────┐
│ page 0 │ page 1 │ page 2 │ page 3 │ page 4 │ ...
│  4 KB  │  4 KB  │  4 KB  │  4 KB  │  4 KB  │
└────────┴────────┴────────┴────────┴────────┘
```

Page N lives at `offset = N × 4096`. No scanning: jump there, read 4 KB. The
file becomes a giant array of pages.

### Why fixed-size blocks

1. **Hardware works in blocks.** Disks and SSDs read and write sectors
   (512 B or 4 KB). The OS caches files in 4 KB pages. Matching sizes means
   one read is exactly one block.
2. **Page IDs work like pointers.** A B+ tree node says "my child is page
   42": a 4-byte number, one jump to follow.
3. **Space can be reused in place.** An emptied page goes on a free list and
   gets reused. The log can never do that.
4. **Caching is simple.** A cache is just "N slots of 4 KB" (brick 6, the
   buffer pool).

### The price

- **Wasted space:** a page holding 100 bytes still takes 4 KB.
- **Records must fit:** big values need **overflow pages** (chains of pages).
- **Updates happen in place:** overwriting a page mid-file risks torn page
  writes. That is exactly what the WAL protects against, so the log from
  bricks 2–3 gets a new job.

### Wait, aren't we appending everything?

Not any more. Pages are a deliberate switch from append-only to
**update-in-place**, and afterwards there are **two files** with different
rules:

```
data file (pages):  [page 0][page 1]...[page 7]...   ← pages overwritten where they sit
log file (WAL):     [rec][rec][rec]...               ← still append-only, like today
```

Why switch? A B+ tree is pages pointing to each other by page ID. Changing a
key rewrites its page **in the same place**, so every pointer to that page
stays valid. If the new copy were appended instead (say as page 912), the
parent's pointer would have to change, so the parent gets a new copy too,
and so on up to the root, on every change.

That ripple is actually a real design: **copy-on-write (CoW) B+ trees**
(LMDB, BoltDB) never overwrite a page; they write new copies of the changed
page and every page above it, then switch the root.

| | Update-in-place + WAL | Copy-on-write B+ tree |
|---|---|---|
| Used by | SQLite, Postgres, InnoDB | LMDB, BoltDB |
| Changing 1 key writes | 1 page + a log record | ~3–4 pages (path to root) |
| Torn pages | possible → WAL needed | impossible: old pages untouched |
| Old pages | overwritten | garbage until reused |

ocky takes the update-in-place + WAL path (SQLite/InnoDB style), reusing the
log from bricks 2–3. CoW is a possible side quest.

### Why in-place updates need the WAL (torn pages)

With the log, a crash can only damage the **new** write: old records are
never touched, and a torn tail is cut off (brick 3).

With pages, changing one key means **overwriting the whole page where it
sits**. Disks only guarantee that a single sector (512 B, sometimes 4 KB) is
written all-or-nothing, so a crash can leave a 4 KB page half new, half old:
a **torn page**. Now the old version is gone *and* the new one is incomplete.
All keys on that page are lost, and if it is a B+ tree node, the pointers to
its children too. A page checksum detects this but cannot bring data back.

Fix, the write-ahead rule: **before overwriting a page, write the change to
the log and fsync.**

```
1. append "page 7 new contents" to the log, fsync
2. overwrite page 7 in the file
```

| Crash during | After restart | Recovery |
|---|---|---|
| step 1 | log tail torn, page 7 untouched (old) | truncate torn tail (brick 3): consistent old state |
| step 2 | page 7 torn, log has full new version | replay the log, rewrite page 7 |
| after both | all fine | nothing |

Every case ends consistent. The append/fsync/CRC/truncate code from bricks
2–3 is reused; only its job changes, from *being* the database to
*protecting* it.

How real databases do it:

- **Postgres "full page writes":** the first change to a page after a
  checkpoint puts the **entire page image** in the WAL.
- **SQLite WAL mode:** new page versions go only to the WAL; the main file
  is updated at checkpoint, with the WAL still holding full copies.
- **MySQL InnoDB doublewrite buffer:** write each page to a scratch area
  first, then to its real place; a torn real write is restored from the
  scratch copy.

### Page sizes in real databases

| Database | Page size |
|---|---|
| SQLite | 4 KB default (512 B–64 KB configurable) |
| Postgres | 8 KB |
| MySQL InnoDB | 16 KB |
| Turso | 4 KB |

ocky uses **4 KB**, matching the OS page size and SQLite.

### What pages do and do not give you

Pages let you jump to a **page** by its number (`id × 4096`), nothing more.
They do not find a record by its content: "which page holds key `alice`?"
cannot be answered by the pager, so without more structure the only option
is a **full scan** of every page.

| Layer | Answers | Brick |
|---|---|---|
| Pager | page ID → page | 4 |
| Slotted page | (page, slot) → record | 4, step 5 |
| B+ tree | key → (page, slot) | 5 |
| Secondary index | other field (e.g. city) → key | later |

The (page, slot) pair is a **record ID**. Postgres exposes it as `ctid`:
`SELECT ctid, * FROM t` shows values like `(0,1)`, page 0, slot 1.

The B+ tree keeps keys sorted across pages with a tree of signpost pages
above them, so a key is found in ~3–4 page reads even among billions.
Searching by another field needs a **secondary index** (`CREATE INDEX`):
another B+ tree sorted by that field, pointing back to the records.

### Where this goes

```
brick 4:  file = array of pages                  ← pager
brick 5:  B+ tree nodes = pages, children = page IDs
brick 6:  hot pages cached in RAM                ← buffer pool
later:    log = WAL protecting page writes
```

## The pager

`pager/pager.go` treats a file as an array of 4 KB pages.

```go
const PageSize = 4096
type PageID uint32

func Open(path string) (*Pager, error)
func (p *Pager) NumPages() uint32
func (p *Pager) ReadPage(id PageID) ([]byte, error)
func (p *Pager) WritePage(id PageID, data []byte) error
func (p *Pager) Allocate() (PageID, error)
func (p *Pager) Sync() error
func (p *Pager) Close() error
```

### Design notes

- **`PageID` is a `uint32`:** 4 billion pages × 4 KB = files up to 16 TB.
  SQLite also numbers pages with 32 bits. A named type (instead of a plain
  `uint32`) documents intent and stops page IDs being mixed up with other
  numbers by accident.
- **No `O_APPEND`:** pages are written at their own offsets anywhere in the
  file. Go even refuses `WriteAt` on a file opened with `O_APPEND`.
- **`ReadAt` / `WriteAt`** take an absolute offset (`id × PageSize`) and do
  not move a shared file cursor (they map to the `pread`/`pwrite` system
  calls). Unlike `Read`, `ReadAt` returns an error whenever it reads fewer
  bytes than asked, so no `io.ReadFull` loop is needed.
- **`Allocate`** appends a zero-filled page and returns its ID. Pages are
  never handed out by `WritePage` past the end, so the file never has holes.
- **No fsync per write.** `WritePage` only hands bytes to the OS. The caller
  decides when pages must be durable, because the WAL rule says the log
  record must reach disk *before* the page does. Syncing inside
  `WritePage` would take that control away.
- **File size must be a whole number of pages.** Anything else
  (`ErrPartialPage`) means a crash cut off a page while it was being
  allocated. Step 3/4 decide how to recover from it.
- **Not safe for concurrent use.** `numPages` changes on `Allocate`. The
  layer above (B+ tree, buffer pool) will hold the lock, so the pager stays
  simple.

### Tests

| Test | Proves |
|---|---|
| `TestNewFileIsEmpty` | new file has 0 pages |
| `TestAllocate` | IDs 0, 1, 2 in order; file grows by 4 KB each; new pages are zeros |
| `TestWriteReadPage` | write in any order, overwrite in place, read back |
| `TestPageOffsets` | page 2 really sits at byte 8192 in the raw file |
| `TestReopen` | pages and page count survive close/open |
| `TestOutOfRange` | reading or writing past the end is refused |
| `TestBadPageSize` | writes must be exactly one page |
| `TestPartialPageFile` | a file with stray bytes after the last page is refused |

## Page 0: the header page

```
offset 0   "OCKYPAGE"   8 bytes   magic
offset 8   version = 1  4 bytes
offset 12  page size    4 bytes   4096
offset 16… zeros                  reserved: root page ID, free list, ...
```

- **A new file** gets its header page written and fsynced immediately, so a
  brand-new page file is exactly 4096 bytes. **Data pages start at 1.**
- **An existing file** has page 0 checked on open: wrong magic
  (`ErrNotPageFile`), unknown version (`ErrUnsupportedVersion`) or a
  different page size (`ErrPageSizeMismatch`) means refuse. An ocky *log*
  file starts with `OCKY` but not `OCKYPAGE`, so the two cannot be confused.
- **Page 0 belongs to the pager.** `WritePage(0, ...)` returns
  `ErrHeaderPage`; later header fields will get dedicated pager methods.

### Design notes

- **Why a whole 4 KB page for 16 bytes?** It keeps "page N is at
  N × 4096" true with no exceptions, and leaves room for the fields the
  database needs to find everything else: the B+ tree's root page ID and the
  head of the free list. SQLite keeps its 100-byte header at the start of
  page 1 (SQLite numbers pages from 1) and uses the rest of that page for
  data.
- **Why store the page size?** A file written with 8 KB pages and read with
  4 KB pages would have every offset wrong. Storing it turns a silent mess
  into a clear error. (SQLite stores it too, and allows choosing it per
  database.)
- **Why not store the page count?** It can always be computed from the file
  size (`size / 4096`). Storing it twice invites the two to disagree after a
  crash. SQLite does store it, but then has to validate it against the file
  size anyway.

### Where things live now

| | Log file (`store`) | Page file (`pager`) |
|---|---|---|
| Used by the shell | yes, `ocky.db` | not yet (tests only) |
| Header | 8 bytes: `OCKY` + version | page 0: `OCKYPAGE` + version + page size |
| Adding data | append records | `Allocate` + `WritePage` in place |

In brick 5 they meet: `ocky.db` becomes the page file (B+ tree) and the log
becomes the WAL next to it, like SQLite's `mydb` + `mydb-wal`.

## Page checksums

Every page ends with a CRC32-C of its other 4092 bytes:

```
┌──────────────────────────────────┬───────┐
│        usable bytes (4092)       │ crc32 │
└──────────────────────────────────┴───────┘
```

- **Callers only see the 4092 usable bytes** (`pager.UsableSize`).
  `WritePage` takes 4092 bytes and appends the CRC (`seal`); `ReadPage`
  verifies it and returns 4092 bytes (`verify`). Callers cannot forget the
  checksum or overwrite it.
- **A damaged page** gives `ErrChecksum` with the page number. Other pages
  stay readable: damage is contained to one page, unlike the log, where one
  bad record blocks everything after it.
- **`Allocate`** writes a sealed zero page, so a new page is immediately
  readable. (A raw zero page would fail its check: the CRC of 4092 zeros is
  not zero.)
- **The header page is checksummed too.** `checkHeader` checks the magic
  *before* the checksum, so opening an unrelated file says "not an ocky page
  file", not "checksum mismatch".
- Same algorithm as the log. Turso's optional page checksums use XXH3-64 in
  the last 8 bytes; Postgres stores a 16-bit checksum in its page header.

The format version stays 1: the checksum-less layout from step 3 never left
this branch, so no real file has it.

### Detection is not repair

A checksum tells us page 7 is torn; it cannot bring the old or new contents
back. Repair needs a full copy of the page somewhere else: the WAL (see
"Why in-place updates need the WAL" above). That is brick 5 onwards.

## Partial last page: automatic recovery

Only `Allocate` (and header creation) ever grows the file; `WritePage` only
overwrites existing pages. So a file that is not a whole number of pages can
only mean an `Allocate` was interrupted by a crash before it returned. No
caller ever received that page ID, so cutting the partial page off loses
nothing, the same reasoning as the torn log tail in brick 3.

`Open` truncates to the last whole page, fsyncs, and reports the dropped
byte count through `RecoveredBytes()`. A file smaller than one page (crash
while creating the header) is truncated to zero and gets a fresh header.

| Test | Proves |
|---|---|
| `TestChecksumStored` | the last 4 bytes on disk are the CRC32-C of the other 4092 |
| `TestChecksumDetectsDamage` | one flipped byte in page 1 → `ErrChecksum`; page 2 still reads fine |
| `TestPartialPageRecovered` | 100 stray bytes after page 1 are cut off; page 1 intact |
| `TestTornHeaderRecovered` | a 6-byte file becomes a fresh 1-page file |
| `TestBadHeader` (damaged header case) | valid magic but bad CRC → `ErrChecksum` |
