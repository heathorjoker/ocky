# Brick 4: Pages

**Branch:** `Brick4` · **Code:** `pager/pager.go`, `page/page.go`, `cmd/ockypage/main.go` · **Status:** done

## Plan

1. Why pages exist ✅
2. The pager: read and write page N of a file ✅
3. Page 0, the file header page: magic, version, page size ✅
4. Page checksums ✅
5. The slotted page: insert and read variable-size records in one page ✅
6. Delete records and compact the page ✅
7. A page-dump tool, README, push ✅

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
4. **Caching is simple.** A cache is just "N slots of 4 KB" (brick 7, the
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
brick 6:  log = WAL protecting page writes
brick 7:  hot pages cached in RAM                ← buffer pool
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
offset 16  root page    4 bytes   the B+ tree's root (added in brick 5), 0 = none
offset 20… zeros                  reserved: free list, ...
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

## The slotted page

The pager hands out 4092 blank bytes. The slotted page (`page/page.go`)
decides how many records of different sizes share them, and gives each one
a number: its **slot**.

### Which page does a record go in?

Not this layer's decision. The rule it enforces: **a record is never split
across pages**. If it does not fit, `Insert` returns `ErrPageFull` and the
caller uses another page:

- **Heap** (unordered pile of records, Postgres tables): any page with room.
  Postgres keeps a **free space map** so it does not check every page; if
  none has room, allocate a new page.
- **B+ tree** (ocky, brick 5): the key's sort order decides the page. If that
  page is full it **splits**: half its records move to a new page and the
  parent page learns about it.

A record bigger than a page uses **overflow pages**: a piece stays in the
page with a pointer to a chain of extra pages (SQLite overflow pages,
Postgres TOAST). ocky postpones this and will refuse oversized records.

### Layout

```
byte:  0    2    4           8           12                   4073       4082     4092
       ┌────┬────┬───────────┬───────────┬────────────────────┬──────────┬──────────┐
       │ 2  │4073│ (4082,10) │ (4073,9)  │       free         │bob=paris │alice=rome│
       └────┴────┴───────────┴───────────┴────────────────────┴──────────┴──────────┘
        count freeEnd slot 0    slot 1                          ▲
                │                                               │
                └───────── "records start here" ────────────────┘
```

| Bytes | Field | Meaning |
|---|---|---|
| 0–1 | `numSlots` | how many slots exist |
| 2–3 | `freeEnd` | the **address** where the record area begins (a number, not the records) |
| 4 + 4i | slot i | `offset(2) + length(2)` of record i |
| … | free space | between the end of the slots and `freeEnd` |
| `freeEnd`…4092 | records | newest first |

All numbers are big-endian `uint16`; 4092 < 65536, so 2 bytes hold any offset.

`Insert(rec)`: check `len(rec) + 4 <= FreeSpace()`, copy the record to
`freeEnd - len(rec)`, write the new slot, move `freeEnd` left, add 1 to the
count. `Get(i)`: read slot i, return those bytes.

`FreeSpace = freeEnd - (4 + numSlots×4)`.

### Questions asked along the way

**What is a slot?** A small fixed-size entry near the start of the page,
`(offset, length)`, saying where one record sits. Like a table of contents:
"chapter 1 starts at byte 4082". It gives three things:

1. Record N is found in one step: slot N is at a known spot, `4 + N×4`. No
   walking through records 0…N−1, which all have different sizes.
2. Stable addresses. If records move inside the page (compaction, step 6),
   only the offsets in the slots change. Slot 1 stays slot 1, so the record
   ID (page, slot) stays valid.
3. Cheap deletes: mark the slot empty (step 6).

**Why does slot 0 point at the last bytes of the page and slot 1 before it?**
Records are placed from the end of the page backward, in insertion order:
the first record takes the last bytes, the next one goes just before it.
The slot array grows forward from the start. Two things grow with unknown
final sizes, so they start at opposite ends and the page is full only when
they meet. Records growing forward would need the slot area reserved up
front: too small wastes the page on many tiny records, too big wastes it on
a few large ones. The order of records in the page does not matter; the B+
tree will keep the *slots* sorted by key.

**Where is the count stored?** In the page's own first 2 bytes, not in a Go
variable. The page goes to disk as-is, so everything needed to understand
it must be inside it; after a restart, `ReadPage` returns the bytes and the
first 2 say how many records there are. `Page` in Go is a thin wrapper
around the byte slice, and every method reads and writes the bytes directly.

**The CPU is little-endian, so is the count stored at the end of the page?**
No. Endianness is the byte order **inside one number**, not where the
number lives. The count is always at bytes 0–1; big-endian puts `00 02`
there, little-endian would put `02 00`. *Where* a field lives is our layout
choice. And the CPU's byte order never reaches the file:
`binary.BigEndian.PutUint16` writes `00 02` on any machine.

**Why does the layout list `freeEnd` at bytes 2–3 if records are at the
end?** Bytes 2–3 hold a **number**: the address where the records begin
(4073 above). The records themselves stay at the end. All bookkeeping is at
the front, all data at the back, free space in the middle.

### Design notes

- **No file access.** `page` works on a byte slice; the pager reads and
  writes it. Layers stay separate and each can be tested alone.
- **`Init` vs `Wrap`.** `Init` formats an empty page (a fresh page from
  `Allocate` is all zeros, and `freeEnd = 0` would be nonsense). `Wrap`
  opens an existing page and checks every slot points inside the page.
  The CRC catches disk damage; `Wrap` catches a page that was never a
  slotted page, or a bug that wrote nonsense, before `Get` trusts it.
- **A failed insert changes nothing**: the space check happens before any
  byte is written.
- **`Get` returns a copy**, so the caller can keep the record after the
  page buffer is reused. Real engines often return a slice into the page
  (zero-copy) and rely on the caller to be careful.
- **Empty records are allowed.** A slot with length 0 is still a record.

### Tests

| Test | Proves |
|---|---|
| `TestEmptyPage` | a new page has 0 slots and 4088 bytes free |
| `TestInsertGet` | slots number 0, 1, 2…; every record reads back, empty one included |
| `TestExactBytes` | the exact bytes of the example above: `00 02 0F E9 0F F2 00 0A 0F E9 00 09` |
| `TestPageFull` | 39 × 100-byte records fit, the 40th gets `ErrPageFull` and changes nothing, a 28-byte exact fit still goes in |
| `TestBadSlot` | slots −1, 1, 99 on a one-record page → `ErrBadSlot` |
| `TestGetReturnsCopy` | changing the returned record does not change the page |
| `TestWrap` | an initialized page can be reopened from its bytes |
| `TestWrapRejectsBadPages` | all-zero page, slot pointing past the end, absurd slot count → `ErrCorrupt` |
| `TestThroughPager` | write a slotted page through the pager, reopen the file, both records are there |

## Delete and compact

`Delete(i)` sets slot i to `(0, 0)`, an **empty slot**, and leaves the
record's bytes where they were: a **hole**. Offset 0 is the page header, so
no live record can have it, which makes `(0, 0)` a safe marker.

The slot itself stays. Removing it would shift every later slot down by one
and change their record IDs. A later `Insert` reuses the first empty slot.

### Why close the holes?

`Insert` writes only into the **gap** between the slots and `freeEnd`. A hole
sits among the records, where `Insert` never looks:

```
full page:
[hdr|s0 s1 s2|        |  C (100)  |  B (100)  |  A (100) ]
                gap=0

Delete(1), B gone:
[hdr|s0 s1 s2|        |  C (100)  |///hole///|  A (100) ]
                gap=0               100 bytes free, but not in the gap

Insert(50 bytes) → would fail, though 100 bytes are free
```

| Option | Result |
|---|---|
| Keep holes | correct, but the space is lost; pages fill with dead bytes, the file grows |
| Reuse holes directly (list of holes) | works, but holes get chopped small: a 30-byte and a 20-byte hole cannot take a 40-byte record (**fragmentation**) |
| **Compact** | slide records together; all free bytes become one gap again |

It is not mainly about RAM: the page is the same 4 KB on disk and in memory.
Wasted bytes mean more pages, so more disk, more reads per scan, and fewer
useful records per cached page.

### Compaction is lazy

`Compact` does not run on every delete. `Insert` calls it only when the
record does not fit in the gap but does fit in gap + holes. Most deletes
cost nothing extra.

`Compact` copies every live record, in slot order, to the end of the page
(slot 0 at the very end, as after fresh inserts), updates each slot's
offset, and zeroes the freed bytes so deleted data does not linger in the
file. Slot numbers never change: this is the payoff of the slot
indirection.

After deleting `alice=rome` from the example and compacting:

```
00 02 | 0F F3 | 00 00 00 00 | 0F F3 00 09 | 00 00 ... | bob=paris
count   freeEnd  slot 0        slot 1                    4083..4092
=2      =4083    empty         (4083, 9)
```

`FreeSpace` now counts gap + holes, the bytes an `Insert` can really use.
A record of n bytes needs n of them, plus 4 for a new slot unless an empty
slot is reused.

### How `Compact` moves the records

It does **not** create a new page in the file. It uses a 4 KB scratch
buffer in RAM for a moment:

```go
tmp := make([]byte, 4092)        // 1. scratch buffer, all zeros
off := 4092
for each live slot, in slot order:
    off -= length
    copy(tmp[off:], record)      // 2. record to its new spot in tmp
    setSlot(i, off, length)      // 3. update the slot in the real page
clear(page[slotsEnd:off])        // 4. zero the real page's free area
copy(page[off:], tmp[off:])      // 5. packed records back into the real page
setFreeEnd(off)
```

Same page ID, same slot positions, same slot numbers; only the offsets in
the slots and the record bytes move. Nothing goes to disk: `Compact` only
rearranges the buffer, and the file changes when the caller does
`WritePage`.

**Why the scratch buffer?** Records are not always in offset order: slot
reuse can put slot 0's record *in front of* slot 2's. Packing in place,
slot by slot, moving slot 0 to the end would overwrite slot 2's record
before it has been moved. Reading every record from the untouched original
avoids that. In-place compaction is possible (move records in offset
order, from the end) but trickier; SQLite also defragments through a
temporary copy of the page.

### Real databases

- **SQLite** keeps a linked list of holes ("freeblocks") inside the page,
  reuses one when a record fits, and defragments the page when none does.
- **Postgres** marks deleted rows dead and prunes and compacts a page when
  it needs room (and in `VACUUM`).

### Reusing a slot reuses a record ID

After `Delete(5)` and an `Insert`, (page, 5) names a different record. Fine
for ocky: the B+ tree will update its own entries when it deletes. Postgres
is careful here: it only reuses a slot after `VACUUM` has removed every
index entry pointing to it, or an index could lead to the wrong row.

### Tests

| Test | Proves |
|---|---|
| `TestDelete` | deleted slot → `ErrDeleted`; others keep their numbers; slot count stays; free space grows by the record's size; double delete → `ErrDeleted`, missing slot → `ErrBadSlot` |
| `TestCompactExactBytes` | the exact bytes above; the freed bytes are all zero |
| `TestInsertReusesEmptySlot` | insert after a delete takes slot 0 again, slot count stays 2 |
| `TestInsertCompactsWhenNeeded` | the full-page example: 50-byte insert into a 100-byte hole compacts, gets slot 5, every other record intact |
| `TestPageFullCountsHoles` | with a 100-byte hole, 101 bytes → `ErrPageFull`, 100 bytes fit |
| `TestWrapAcceptsEmptySlot` | a page with an empty slot reopens; slot `(0, 5)` → `ErrCorrupt` |

<!-- playground: pages -->

## Looking inside: `ockypage`

`cmd/ockypage` is a dump tool for page files, like `xxd` for the log in
brick 2 but aware of the page layout.

```sh
go run ./cmd/ockypage demo demo.db   # create a sample file (refuses to overwrite)
go run ./cmd/ockypage demo.db        # one line per page
go run ./cmd/ockypage demo.db 2      # header, gap, holes, slots, records of page 2
go run ./cmd/ockypage repair demo.db # cut off a partial last page
```

The demo file:

| Page | Contents | Shows |
|---|---|---|
| 0 | file header | magic, version, page size |
| 1 | alice, bob, carol | records growing from the end, slot 0 at 4082 |
| 2 | dave, erin, frank, then erin deleted | an empty slot and a 10-byte hole |
| 3 | as page 2, then `gus=bern` inserted | slot 1 reused; erin's hole **still there**: gus fit in the gap, so no compaction (lazy) |
| 4 | allocated, never initialized | all zeros, not a slotted page |

Listing and showing open the file with `pager.OpenReadOnly` and never
change it (see "Looking vs repairing" below). `repair` uses the normal
`Open`. Neither creates a missing file.

### Experiments

1. `ockypage demo.db 3`: find erin's hole. The record area is 4054..4092,
   38 bytes, holding 9 + 8 + 11 = 28 live bytes.
2. Copy the file and flip a byte inside page 1:
   `cp demo.db exp.db; printf 'X' | dd of=exp.db bs=1 seek=5000 conv=notrunc`.
   Listing `exp.db` shows `page checksum mismatch` for page 1; the other
   pages are fine.
3. Cut `exp.db` mid-page (`truncate -s 18000 exp.db`) and list it: the tool
   warns `1616 stray bytes after the last whole page`, and `ls -l` still
   shows 18000 bytes. Then `ockypage repair exp.db`: `removed 1616 bytes`,
   the file is 16384 bytes, and a second repair says `nothing to repair`.

## What brick 4 built

```
cmd/ockypage   look inside a page file
page/          records inside one page: Insert, Get, Delete, Compact  → (page, slot)
pager/         page N of a file: ReadPage, WritePage, Allocate, Sync  → page ID
file           4 KB pages, page 0 = header, CRC at the end of each
```

Still missing, and coming in brick 5:

- **Which page holds key `alice`?** Nothing answers that yet. The B+ tree
  does: its nodes are slotted pages, its records are keys (and child page
  IDs in the inner nodes), kept sorted by key.
- **Safe overwrites.** `WritePage` can tear a page in a crash; the
  checksum detects it but cannot repair it. The log returns as the WAL.
- **The shell still uses the log store.** It switches once the B+ tree
  works.

## Looking vs repairing: the read-only pager

The first version of `ockypage` opened files with `pager.Open`. On a file
cut to 18000 bytes (4 whole pages + 1616 bytes of page 4), `Open` assumes
an interrupted `Allocate` and **truncates the file** (step 4 recovery). So
merely looking at the file changed it. Harmless here, since a partial page
never held anything, but surprising: a dump tool is what you reach for when
investigating a damaged file, and it "fixed" the evidence first.

Now there are two ways to open:

| Who opens | How | Partial last page |
|---|---|---|
| the database, tests, anything that writes | `pager.Open` (unchanged) | **cut off automatically**, reported by `RecoveredBytes` |
| `ockypage FILE`, `ockypage FILE ID` | `pager.OpenReadOnly` | **left in place**, reported by `StrayBytes` |
| `ockypage repair FILE` | `pager.Open` | cut off, on purpose |

**"I want to delete the stray bytes and continue."** That is the normal
open, and it is automatic: the database cuts them and carries on, as with
the torn log tail in brick 3. `ockypage repair` does the same thing as an
explicit command.

`OpenReadOnly`:

- opens with `O_RDONLY`, so the operating system itself refuses writes;
- never creates a file (a missing file is an error);
- returns `ErrReadOnly` from `WritePage`, `Allocate` and `Sync`;
- refuses a file smaller than one page (`ErrNotPageFile`): `Open` would
  write a fresh header, read-only cannot;
- checks the header like `Open`.

Real tools split the same way: `fsck -n` only checks, `fsck` repairs; a
SQLite database opened read-only does not run recovery.

| Test | Proves |
|---|---|
| `TestReadOnlyLeavesStrayBytes` | 100 stray bytes reported, file size unchanged, page 1 readable; a normal `Open` afterwards still cuts them |
| `TestReadOnlyRefusesWrites` | `WritePage`, `Allocate`, `Sync` → `ErrReadOnly`; file bytes identical |
| `TestReadOnlyMissingFile` | `os.ErrNotExist`, and no file created |
| `TestReadOnlyTooSmall` | a 6-byte file → `ErrNotPageFile`, bytes untouched |
| `TestReadOnlyChecksHeader` | an all-zero page 0 → `ErrNotPageFile` |
