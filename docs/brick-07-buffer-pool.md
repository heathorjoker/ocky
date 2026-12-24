# Brick 7: Buffer pool

**Branch:** `Brick7` · **Code:** `pool/pool.go`, `wal/view.go`, `cmd/ocky/main.go` · **Status:** done ✅

## The problem

Since brick 6, every page ocky reads comes from a file: the log if it has a
copy, the database file otherwise. Even the root, which every single `get`
needs, is read from disk again and again.

Reading a file is far slower than reading RAM:

| Where the page is | About how long one read takes |
|---|---|
| RAM | 0.0001 ms |
| operating system's file cache (RAM, but behind a system call) | 0.001–0.01 ms |
| SSD | 0.05–0.1 ms |
| spinning disk | 5–10 ms |

The operating system does keep recently read file data in RAM, which helps a
lot. But each read still costs a system call, a copy and a checksum check, and
the operating system does not know that the root is far more important than
some old leaf.

## The idea

Keep a fixed number of pages in RAM, in the **buffer pool**. Before reading
a page from a file, look there first.

```mermaid
flowchart LR
  A["read page 7"] --> B{"in the<br/>buffer pool?"}
  B -->|"yes: hit"| C(["done, no disk"])
  B -->|"no: miss"| D["read it from<br/>log or file"]
  D --> E["put it in the pool,<br/>making room if full"]
  E --> C
```

The pool has room for a fixed number of pages, say 256 (1 MB). When it is full
and a new page comes in, one page has to leave. Choosing which one is the
interesting part.

### Where it fits

```
btree  →  basket  →  buffer pool  →  view  →  log / database file
          (one change)  (new)       (newest committed state)
```

The basket holds the change that is running. The buffer pool remembers pages
of the committed state. Because ocky's log already has every committed page,
the pool never holds a page that exists nowhere else, so throwing a page out of
the pool is free: it does not have to be written anywhere first.

That is a big simplification compared with Postgres, where changed ("dirty")
pages live only in the pool for a while and must be written before they can
leave.

## Plan

1. What a buffer pool is and where it goes ✅
2. Page slots and a page table: a fixed number of slots, and a map from page
   number to slot, so a lookup is one step ✅
3. Making room: when all slots are full, the **clock** algorithm picks a page
   that was not used recently ✅
4. Changed pages go into the pool at commit, so reading them right after a
   `set` does not need the log ✅
5. Counting hits and misses, and a `stats` command in the shell ✅

## Step 2: page slots and a page table

The pool is a row of **slots**, each with room for one page, plus a **page
table** that says which page sits in which slot:

```
page table              slots
page 1  → slot 2        slot 0: page 9
page 9  → slot 0        slot 1: (free)
page 14 → slot 3        slot 2: page 1
                        slot 3: page 14
```

Finding a page is one look into the page table, however big the pool is. No
searching through the slots.

| Operation | What happens |
|---|---|
| `Get` page 7 | page table has it? hand out a **copy**. Otherwise "not here" |
| `Put` page 7 | already there? replace it. Otherwise take a free slot |
| `Drop` page 7 | forget it; its slot becomes free |

### Keeping it correct

A pool that hands out an **old** version of a page would be worse than no pool.
So when a change is committed, every page it touched is dropped from the pool.
The next read fetches the new version from the log.

A change that fails does not touch the pool at all: the pool still holds pages
of the last committed state, which is exactly what reads should see.

### Not finished yet

When every slot is taken, a new page simply is not kept. Step 3 fixes that.

## Step 3: making room with the clock

When every slot is taken and a new page comes in, one page has to leave. The
ideal would be the page that will not be needed for the longest time, but
nobody knows the future. The usual guess: a page **not used recently** will
probably not be needed soon either.

"Least recently used" (LRU) keeps all pages in order of their last use. That
means rearranging a list on every single read, under a lock. The **clock**
gets nearly the same result much more cheaply:

- Every slot has a mark. Reading a page sets its mark.
- A hand points at one slot, like the hand of a clock.
- To make room, the hand moves forward:
  - marked page: **second chance**. Clear the mark, move on.
  - unmarked page: it leaves.

```
   slot 0: page 9  ✓          hand at slot 0, all full, page 22 comes in
   slot 1: page 1             slot 0 marked   → clear the mark, move on
   slot 2: page 14 ✓          slot 1 unmarked → page 1 leaves, page 22 goes there
   slot 3: page 3
```

A page read often, like the root, always has its mark back by the time the hand
comes round again, so it stays without any special rule. A page read once and
never again is gone after one round.

### Why not just throw out a random page?

That works surprisingly well too, but it may throw out the root, and then the
very next `get` has to read it from disk again. The clock costs one bit per slot
and keeps the pages that matter.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestSecondChance` | three slots, followed by hand: the marked page survives |
| `TestHotPageStays` | 500 pages pass through 8 slots; the one page read in between never leaves |

## Step 4: changed pages go into the pool at commit

Step 2 dropped every changed page from the pool at commit, to be safe. But a
page that was just changed is very likely to be read again soon: the next `get`
of the same key, or the next `set` in the same leaf. Dropping it meant reading
it back from the log at once.

Now the new version goes **straight into the pool**, replacing the old one:

```mermaid
sequenceDiagram
  participant B as basket
  participant L as log
  participant P as buffer pool
  B->>L: pages + ✓, fsync
  L-->>B: safe
  B->>P: new versions of the same pages
  Note over P: the next read finds them here
```

The order matters: the pool gets the new pages only **after** the fsync. If the
commit fails, the pool keeps the old versions, which is still the committed
state.

This is the moment ocky's design meets the Postgres picture from brick 6: reads
of recently changed pages come from RAM, and the log is read only for pages
that left the pool before the checkpoint, and after a crash.

### Test worth reading

`TestPoolKeepsCommittedPages` changes a key and reads it back: **zero** reads
of the log.

## Step 5: counting, and a `stats` command

The pool now counts three things:

| Count | Means |
|---|---|
| **hits** | a read found its page in RAM |
| **misses** | a read had to go to the log or the database file |
| **evictions** | a page left to make room |

The shell shows them:

```
ocky> stats
buffer pool: 1 of 256 pages in use (4 KB)
reads: 600 from RAM, 0 from disk (100.0% from RAM)
pages that left to make room: 0
```

With 300 records the whole tree is one leaf, so everything comes from RAM.

### Is it faster?

A benchmark reads random keys out of 20,000 records (about 120 pages, so they
all fit in the pool):

| | Time per `get` | Reads from RAM |
|---|---|---|
| pool with 1 slot (practically none) | 8.0 µs | 0% |
| pool with 256 slots | 3.5 µs | 98% |

More than twice as fast, although the operating system already keeps the file
in its own cache. On a cold disk, the difference would be far bigger: each miss
could cost 0.1 ms on an SSD instead of 0.004.

The remaining 2% are the first reads of each page, before it was in the pool.

## Choices

| Question | Plan | Why |
|---|---|---|
| How many pages? | 256 (1 MB), changeable | the upper levels of a tree with ~100,000 records fit easily |
| Which page leaves? | clock (second chance) | nearly as good as "least recently used", and much cheaper |
| Dirty pages? | none: committed pages are already in the log | leaving the pool never needs a write |
| Hand out the page itself, or a copy? | a copy | the tree changes pages it reads; a copy keeps the pool's page correct. Real databases avoid the copy with "pinning", which is more complex |
| Several goroutines? | one lock inside the pool | readers run at the same time and all use the pool |

## Questions to think about

- Why does the root almost never leave the pool, without any special rule?
- What happens to the pool when a change fails and its basket is thrown away?
- When would a bigger pool not help at all?
