# Brick 6: Write-ahead log

**Branch:** `Brick6` · **Code:** not started · **Status:** planned

> This is the plan. Details may change while we build it; each step gets its
> own section here once it is done.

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

1. What a write-ahead log is and why it makes changes safe
2. The log file: writing entries with checksums, reading them back, and
   stopping at the first one that is damaged or unfinished
3. One change, all its pages: while a `Put` or `Delete` runs, its pages stay
   in RAM instead of going to the file one by one
4. Commit: the pages and a commit mark go to the log, then one fsync, then `OK`
5. Reading: the newest copy of a page wins, from the log or else from the file
6. Checkpoint: copy pages into the database file, then empty the log
7. Recovery: when ocky starts, finish what the log still holds
8. Power-cut tests: a pretend disk that loses, reorders and tears writes
9. The `ocky` program uses it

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
| Old entries after emptying? | every new log gets a new number, and entries carry it | leftovers of an older log can never be mistaken for new ones |

### What it costs

Every changed page is written twice: to the log, and later to the database
file. Changing one short record puts a whole 4 KB page into the log.

Some of that comes back. The log is written from front to back, which disks do
fastest. And if one page changes 50 times before a checkpoint, the database
file gets it only once.

Postgres saves more by mostly logging what changed inside a page. That makes
the log smaller but repair more complicated. SQLite logs whole pages, and so
will ocky.

## Questions to think about

- Why is the commit mark needed? Is it not enough that all pages are in the
  log?
- The power goes out during recovery itself. What happens at the next start?
- Why must the database file be safely on disk *before* the log is emptied?
