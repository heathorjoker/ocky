# Brick 6: Write-ahead log

**Branch:** `Brick6` · **Code:** `wal/wal.go`, `wal/basket.go` · **Status:** in progress

## The problem

Since brick 5, ocky changes pages **in place**, straight in the database file.
That is fine until the power goes out at a bad moment:

- **A half-written page.** The disk saved only the first part of a page. Its
  checksum no longer fits, and older records in that page are lost with it.
- **A half-finished change.** A split changes several pages. The disk may save
  some of them and not others, in any order.

The checksum *notices* the damage. Nothing can *repair* it, because there is
no second copy.

## The idea

Keep that second copy. Before a page in the database file is touched, its new
version is already safe in another file, the **write-ahead log** (WAL):

```mermaid
flowchart LR
  A["set dave cairo"] --> B["1. change pages<br/>in RAM"]
  B --> C[("2. copy them to the<br/>end of the log")]
  C --> D(["3. answer OK"])
  C -.->|"4. later: checkpoint"| E[("database file")]
```

So at any moment at least one of the two files is complete:

| The power goes out while… | Database file | Log | After restarting |
|---|---|---|---|
| writing to the log | complete | unfinished last change | that change is dropped; it never got an `OK` |
| between the two | complete, but old | complete | pages are copied from the log |
| writing to the database file | may be damaged | complete | pages are copied again |

You can watch all three in the
[playground](playground-tree-and-wal.md): press "Cut the power" at any step.

### Is this not the log from brick 2?

Same idea, smaller job.

| | Log of bricks 2 and 3 | Write-ahead log |
|---|---|---|
| Holds | every change ever made | only what is not in the database file yet |
| An entry is | a command: set `dave` to `cairo` | a copy of a page |
| The truth is in | the log | the database file plus the log |
| Size | grows forever | emptied at every checkpoint |
| Damaged end | cut off | cut off |

## Plan

Small steps; each one is explained first, then built, tested and committed.
The `ocky` program keeps working as it does now until the last step.

1. What a write-ahead log is and why it makes changes safe ✅
2. The log file: writing entries with checksums, reading them back, and
   stopping at the first one that is damaged or unfinished ✅
3. One change, all its pages: while a `Put` or `Delete` runs, its pages stay
   in RAM instead of going to the file one by one ✅
4. Commit: the pages and a commit mark go to the log, then one fsync, then `OK`
5. Reading: the newest copy of a page wins, from the log or else from the file
6. Checkpoint: copy pages into the database file, then empty the log
7. Recovery: when ocky starts, finish what the log still holds
8. Power-cut tests: a pretend disk that loses, reorders and tears writes
9. The `ocky` program uses it (and a new database file gets its name synced,
   see step 2)

Not in this brick: keeping many pages in RAM (the buffer pool, brick 7), and
several `set`s that succeed or fail together (transactions, brick 8). Both
build on the commit mark from step 4.

## Where it fits in the code

The tree does not know about files. It asks for anything that can read, write
and add pages (the `Pages` interface from brick 5, step 5). The log goes
exactly there, so the tree's own code should not have to change much:

```
before:   btree  →  pager  →  ocky-tree.db

after:    btree  →  log layer  →  ocky-tree.db-wal      every change
                        └──────→  pager  →  ocky-tree.db   checkpoints
```

The pager does need a change: today `Allocate` makes the file longer at once,
and the root's page number is written straight into page 0. Both have to go
through the log as well, or a power cut could leave them half done.

## Choices

| Question | Plan | Why |
|---|---|---|
| What goes into the log? | whole copies of changed pages | repairs a half-written page, and repeating it does no harm |
| One file or two? | two: `ocky-tree.db` and `ocky-tree.db-wal` | the log can be emptied without touching the pages |
| When does `set` answer `OK`? | after the log is safely on disk (fsync) | that is the promise the log makes |
| When is the log emptied? | at about 1,000 pages (4 MB), and when ocky closes | small enough to repair quickly, large enough to save writes |
| Old entries after emptying? | every new log gets a random id, and all checksums depend on it | leftovers of an older log can never be mistaken for new ones |

### What it costs

Every changed page is written twice: to the log, and later to the database
file. Changing one short record puts a whole 4 KB page into the log.

Some of that comes back. The log is written from front to back, which disks do
fastest. And if one page changes 50 times before a checkpoint, the database
file gets it only once.

Postgres saves more by mostly logging what changed inside a page. That makes
the log smaller but repair more complicated. SQLite logs whole pages, and so
will ocky.

## Step 2: the log file

The new package `wal` can write a log and read it back. Nothing uses it yet.

```
┌────────┬────────┬────────┬────────┬────────┬───┬────────┬───┬──────────
│ header │ page 1 │ page 2 │ page 3 │ page 0 │ ✓ │ page 2 │ ✓ │ ← new entries
└────────┴────────┴────────┴────────┴────────┴───┴────────┴───┴──────────
           change 1: a split                       change 2
```

| Header, 28 bytes | Size | | Entry | Page copy | ✓ commit mark |
|---|---|---|---|---|---|
| `OCKYWAL` and a zero | 8 | | kind | 1 byte: `1` | 1 byte: `2` |
| version | 4 | | number | 4 bytes: which page | 4 bytes: pages in the database |
| page size | 4 | | contents | 4,092 bytes | none |
| random log id | 8 | | checksum | 4 bytes | 4 bytes |
| checksum | 4 | | **total** | **4,101 bytes** | **9 bytes** |

The contents are 4,092 bytes and not 4,096, because the page's own checksum is
left out. The entry has one already.

### The checksums form a chain

Each checksum is calculated from the entry **and the checksum before it**. The
first one starts from the header:

```mermaid
flowchart LR
  H["header<br/>random id"] -->|checksum| A["page 1"] -->|checksum| B["page 2"] -->|checksum| C["✓"] -->|checksum| D["page 2"]
```

So an entry is only valid in its own place, right after the entries it was
written after. If one is missing, nothing behind it fits any more. And because
each log starts from a different random id, entries left over from an older log
never fit either.

### Can a ✓ arrive before its pages?

Yes. ocky writes the pages first and then the ✓, but a write only hands the
bytes to the operating system. When the power goes out, the disk may have
saved them in another order.

| | Waits for the disk | If the ✓ arrives first |
|---|---|---|
| pages, fsync, ✓, fsync | twice | cannot happen |
| **pages, ✓, fsync** (ocky) | **once** | the chain is broken at the missing page, so the ✓ does not count |

`OK` is answered only after the fsync. So a change that is dropped this way
never got its `OK`.

### Reading it back

`Open` reads from the start. It remembers the place behind the last ✓ for
which everything so far was valid. At the first bad entry it stops, and cuts
the file off at that place.

| `Open` finds | It does |
|---|---|
| no file, or an unfinished header | start an empty log |
| a bad entry, or pages without a ✓ at the end | keep the complete changes, cut off the rest |
| another kind of file, version or page size | refuse, and change nothing |
| a damaged header with entries behind it | refuse: it cannot tell what was in there |

### A small trap: the file's name

A file's name is not stored in the file but in its folder. fsync on a new file
does not always save the name, so after a power cut the file could be gone,
with every change in it. That is why a new log also syncs its folder. The
database file itself still needs the same; that comes with step 9.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestCutAnywhere` | the file cut off after every possible number of bytes |
| `TestDamageAnywhere` | every single byte damaged in turn |
| `TestDiskSavedCommitFirst` | an intact ✓ after a missing page does not count |
| `TestLeftoversOfOlderLog` | intact entries of an older log do not count |

## Step 3: the basket

The log wants a complete change: all its pages, then the ✓. But the tree hands
over its pages one at a time. So something has to collect them first, like a
basket in a shop. Nothing uses it in the `ocky` program yet.

```
                     ┌──────────── basket (RAM) ────────────┐
tree  ── write 2 ──▶ │ page 2   page 3   page 1   root = 3  │ ─▶ step 4: the log
      ── write 3 ──▶ └──────────────────────────────────────┘
      ── read 1  ──▶ in the basket? take it from there
      ── read 7  ──▶ not in it? read the database file
```

| The tree asks to | The basket |
|---|---|
| write a page | keeps a copy; a second write of the same page replaces the first |
| read a page | gives its own copy if it has one, else the one from the file |
| add a page | gives out the next free number; the file does not grow yet |
| move the root | remembers the new root; page 0 does not change yet |

Until the basket is handed over, **nothing on disk has changed**. If something
goes wrong, `Discard` empties it and the change never happened.

### Design questions

- **Why must reads look in the basket first?** A change has to see its own
  work. After a split, the new page exists nowhere else.
- **Did the tree have to change?** Barely. It already talked to "anything that
  can read, write and add pages", so a basket fits in between. Only one thing
  was in the way: the tree kept its own note of which page is the root. After a
  `Discard` that note would have been wrong. Now it always asks the pages
  below.
- **How big does a basket get?** Usually one page, and about three when a leaf
  splits. Only a split all the way up to the root needs more.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestBasketHoldsWholeSplit` | a split's pages are all in the basket, and the file has not changed by a single byte |
| `TestBasketDiscard` | 3,000 changes, every other one thrown away; the tree goes on as if those never happened |

## Questions to think about

- Why is the commit mark needed? Is it not enough that all pages are in the
  log?
- The power goes out during recovery itself. What happens at the next start?
- Why must the database file be safely on disk *before* the log is emptied?
