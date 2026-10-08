# Brick 4: Pages

**Branch:** `Brick4` · **Status:** in progress

## Plan

1. Why pages exist ✅
2. The pager: read and write page N of a file
3. Page 0, the file header page: magic, version, page size, page count
4. Page checksums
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

### Page sizes in real databases

| Database | Page size |
|---|---|
| SQLite | 4 KB default (512 B–64 KB configurable) |
| Postgres | 8 KB |
| MySQL InnoDB | 16 KB |
| Turso | 4 KB |

ocky uses **4 KB**, matching the OS page size and SQLite.

### Where this goes

```
brick 4:  file = array of pages                  ← pager
brick 5:  B+ tree nodes = pages, children = page IDs
brick 6:  hot pages cached in RAM                ← buffer pool
later:    log = WAL protecting page writes
```
