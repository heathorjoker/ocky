# Brick 6: Write-ahead log

**Branch:** `Brick6` · **Code:** `wal/wal.go`, `wal/basket.go`, `wal/commit.go`, `wal/view.go`, `wal/db.go`, `store/treestore.go` · **Status:** done ✅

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
4. Commit: the pages and a commit mark go to the log, then one fsync, then `OK` ✅
5. Reading: the newest copy of a page wins, from the log or else from the file ✅
6. Checkpoint: copy pages into the database file, then empty the log ✅
7. Recovery: when ocky starts, finish what the log still holds ✅
8. Power-cut tests: a pretend disk that loses, reorders and tears writes ✅
9. The `ocky` program uses it (and a new database file gets its name synced,
   see step 2) ✅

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

## Step 4: commit

Now the basket goes into the log:

```mermaid
sequenceDiagram
  participant T as tree
  participant B as basket (RAM)
  participant L as log (disk)
  T->>B: all pages of one change
  B->>L: copies of those pages
  B->>L: page 0, if the root moved
  B->>L: ✓
  Note over L: fsync: wait for the disk
  L-->>T: OK
```

There is **one** wait for the disk per change, however many pages it has. The
database file is not touched at all.

### When the disk does not cooperate

| What goes wrong | Is there a ✓? | What ocky does |
|---|---|---|
| Writing fails, for example on a full disk | no | answers with an error and goes back to the end of the last change; the log can be used again |
| Writing works, but fsync fails | perhaps | answers with an error and takes no more changes until the log is opened again |

**Why so strict about a failed fsync?** Because nobody knows what is on the
disk then: everything, nothing, or a part. Trying again does not help. Some
systems forget what they could not save, so a second fsync says "fine"
although data is missing. Postgres learned this the hard way in 2018 and now
stops and repairs itself from its log instead.

So after a failed fsync the answer is "error", and yet the change may be there
after a restart. No database can avoid that; it can only avoid saying `OK` too
early.

### The log alone is enough

The most useful test keeps an **old** copy of the database file, makes 1,500
random changes, and then builds the newest state from the old copy and the log
alone. Nothing may be missing or different.

It found a bug in step 2 at once: when reading the log back, pages were lost
if they were bigger than the read buffer. The earlier tests only used tiny
32-byte pages and never noticed. `TestRealPageSize` now guards it. Tiny pages
are good for testing, but the real size has to be tested too.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestCommitOrder` | pages, page 0, ✓, and then exactly one fsync |
| `TestLogHoldsEverything` | an old database file plus the log gives the newest state |
| `TestCommitDiskFull` | the disk fills up before each write of a split in turn |
| `TestCommitSyncFails` | no more changes after a failed fsync |

### What it cannot do yet

After a commit, the newest pages are in the log, but reads still go to the
database file, which has the old ones. Step 5 solves that.

## Step 5: reading the newest copy

After a commit, the newest version of a page is in the log, and the database
file still has the old one. So every read follows one rule:

```mermaid
flowchart LR
  A["read page 7"] --> B{"a copy with a ✓<br/>in the log?"}
  B -->|yes| C["take the newest one"]
  B -->|no| D["read the database file"]
```

Searching the whole log for every read would be slow. So ocky keeps a small
list in RAM that says where each newest copy is:

```
log:   [page 1] ✓ [page 1][page 2][page 3][page 0] ✓ [page 2] ✓ [page 1] ⚡
                     ▲                ▲       ▲          ▲         ▲
list:  page 1 ───────┘                │       │          │     no ✓: not in
       page 3 ────────────────────────┘       │          │     the list
       page 0 ────────────────────────────────┘          │
       page 2 ───────────────────────────────────────────┘
```

The list holds **places, not pages**, at most one per page. With a log of
1,000 page copies, it has at most 1,000 short entries. It is not saved anywhere:
opening the log reads it from start to end anyway, and that gives the list
again.

### Three layers

| Layer | Knows |
|---|---|
| Basket | the pages of the change that is running |
| View (new) | the newest complete state: the log laid over the database file |
| Database file | the state at the last checkpoint |

A read starts at the top and goes down until it finds the page.

### Design questions

- **When does a new copy get into the list?** Only after the fsync. If a commit
  fails, the list stays as it was, and reads go on giving the old value.
- **What if a copy in the log is damaged?** Then the read is an error. The
  database file may have an older version of the page, but quietly giving an old
  answer is worse than giving none.
- **What about page 0 and the number of pages?** They are treated the same way:
  the newest ones in the log count. The file may have far fewer pages than the
  database.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestReadsFindTheLog` | 1,500 changes that only go to the log, with 15 restarts; everything is found, and the database file has not changed |
| `TestNewestCommittedCopyWins` | three copies of page 1, the last without a ✓: the second one counts |
| `TestFailedCommitIsInvisible` | after a failed commit, reads give the old value |
| `TestDamagedCopyIsAnError` | no quiet fallback to an old page |

### What it cannot do yet

Nothing ever leaves the log, so it only grows. Step 6 solves that.

## Step 6: the checkpoint

Every change goes to the log, so the log grows. A checkpoint moves the pages
where they belong and empties it:

```mermaid
flowchart LR
  A["1. copy the newest<br/>version of each page"] --> B["2. fsync the<br/>database file"]
  B --> C["3. empty the log"]
```

**The order is everything.** The log is emptied only when the database file is
safely on disk. Look at what each moment would leave behind:

| The power goes out… | Database file | Log | Anything lost? |
|---|---|---|---|
| during 1 | some new pages, some old, perhaps one half-written | complete | no, all pages can be copied again |
| during 2 | the disk has saved some of it | complete | no, same |
| during 3 | complete | old, empty or half-started | no, the file has everything |

Emptying the log first would be deadly: a power cut right after it, and the
changes exist nowhere.

### When does it happen?

- When the log holds 1,000 page copies, about 4 MB.
- When the database is closed. Then the database file alone is complete.

### It saves work

If 50 changes all touched page 1, the log has 50 copies of it. The checkpoint
copies only the newest: **1 write instead of 50**. The pages are also written in
order, front to back, instead of jumping around.

### Design questions

- **What if a checkpoint fails,** say because the disk is full? The log keeps
  everything, and reads go on using it. The `set` that happened to start the
  checkpoint still gets its `OK`, because it is safe in the log. A later one
  tries again.
- **Why does a second try write all pages again,** also those that were already
  copied? After a failed fsync, nobody knows which pages the disk really saved.
- **Why does the emptied log get a new random id?** Every checksum builds on it.
  If old bytes ever show up behind the new header, they do not fit and are
  ignored.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestAutomaticCheckpoint` | 1,500 changes with a tiny limit: the log stays small, and the database file alone is complete after each checkpoint |
| `TestStoppedCheckpoint` | a checkpoint stopped at every single point, with a half-written page: nothing is lost |
| `TestCheckpointOrder` | the log is not touched before the file is synced |
| `TestCheckpointOnlyNewest` | 50 changes to one page, 1 write |

### What it cannot do yet

If **page 0** is the half-written one, ocky refuses to open the database file,
although the log has a good copy. Step 7 takes care of that.

## Step 7: repair when ocky starts

`OpenDB` opens the database file and its log together, and tidies up after a
power cut or crash:

```mermaid
flowchart TD
  A["1. read the log from the start"] --> B["cut off an unfinished<br/>change at the end"]
  B --> C{"2. page 0 of the<br/>database file damaged?"}
  C -->|yes| D["take the newest<br/>page 0 from the log"]
  C -->|no| E
  D --> E["3. checkpoint: copy all pages,<br/>fsync, empty the log"]
  E --> F(["ready"])
```

After a proper close the log is already empty, and all three steps do nothing.

### Why only page 0 needs special care

Every other page is read from the log if the log has a copy, so a half-written
one in the database file does no harm. But the database file checks page 0 the
moment it opens, to see that it is an ocky file at all. If that page is
half-written, the file would refuse to open, although the log has a good copy.
So the good copy goes in first.

If page 0 is damaged and the log has **no** copy, ocky refuses to open. Then
something other than a power cut went wrong, and guessing would be worse.

### What if the power goes out during the repair?

The next start simply does it all again. That is safe because the log holds
**finished pages**, not steps like "add 10". Copying "page 1 looks like this"
once or five times gives the same page 1. And the log is emptied only at the
very end, so every new start still finds everything.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestOpenDBAfterCrash` | 30 changes only in the log, plus an unfinished one: all 30 end up in the file, the unfinished one is gone, the log is empty |
| `TestTornHeader` | a half-written page 0 is repaired from the log; without the log it stays an error |
| `TestRepairStoppedAgain` | the power goes out during the repair, at every single point; the next start still gets everything |

## Step 8: power-cut tests with a pretend disk

All the earlier tests stop the program at chosen points. But a real disk is
nastier than that. After a power cut, the only promise is: **what was synced
is there**. Everything written since the last fsync may be:

| | Example |
|---|---|
| **lost** | the last two pages never reached the disk |
| **saved out of order** | the ✓ is there, a page before it is not |
| **torn** | only the first 1,024 bytes of a page arrived |

So the test runs ocky on a **pretend disk**. The program uses real files, but
the pretend disk remembers which writes were synced. Every third disk
operation, it works out what a power cut *right then* could have left behind,
picking at random which unsynced writes get lost, torn or saved, and in which
order. That gives a **crash image**: a database file and a log, as you would
find them after the restart.

```mermaid
flowchart LR
  A["250 random changes,<br/>checkpoint every 15 pages"] --> B["every 3rd disk operation:<br/>make a crash image"]
  B --> C["open each image<br/>like after a restart"]
  C --> D{"all acknowledged<br/>changes there?"}
```

Each image must contain **every change that got its `OK`**. The change that was
running at that moment may be there or not, but never half of it.

### Results

About 340 power cuts per run, four runs. In every one, nothing acknowledged
was lost. Some images kept the running change, some dropped an unfinished one,
and a few needed page 0 repaired from the log.

### Does the test really catch mistakes?

I broke ocky on purpose, twice:

| Mistake | What the test said |
|---|---|
| no fsync of the database file before emptying the log | a crash image had a damaged page 0 and no copy left in the log |
| no fsync after the ✓ | a change that got its `OK` was missing |

Both are exactly the bugs a WAL exists to prevent, and neither would show up
in normal use. Only a power cut at the wrong moment reveals them.

### What it does not cover

- A disk that **lies** about fsync (some cheap drives say "saved" too early).
  No software can protect against that.
- Damage to bytes that were already safely saved, like the one in the quick
  check on step 2.

## Step 9: the `ocky` program uses the log

The shell works exactly as before, but every `set` and `del` now takes this
path:

```mermaid
flowchart LR
  A["set dave rome"] --> B["basket<br/>(RAM)"]
  B --> C[("log + ✓<br/>fsync")]
  C --> D(["OK"])
  C -.->|"at 1,000 pages<br/>and on exit"| E[("ocky-tree.db")]
```

| | Before brick 6 | Now |
|---|---|---|
| Files | `ocky-tree.db` | `ocky-tree.db` and `ocky-tree.db-wal` |
| A `set` writes | its pages, straight into the database file | its pages and a ✓, at the end of the log |
| Power cut during a split | half a split, a broken tree | nothing lost but the running `set` |
| A failed write | the database became read-only | the change is thrown away; ocky keeps working |
| After a crash, at start | nothing to do, nothing to repair with | `ocky: was not closed properly; repaired…` |

Files from brick 5 open as they are: the database file did not change format.

### A real test

I started `ocky` six times, sent it hundreds of `set`s, and killed it with
`kill -9` at a random moment each time. 459 `set`s had been answered with `OK`;
afterwards the database had 463 keys. Nothing acknowledged was lost, and the 4
extra were finished `set`s whose `OK` had not been printed yet.

### What is still not perfect

- Every `set` waits for its own fsync. Brick 8 (transactions) lets many
  changes share one.
- Reads of recently changed pages go to the log. Brick 7 (buffer pool) keeps
  them in RAM.
- See also [later ideas](later.md#a-log-that-belongs-to-another-database).

## Questions to think about

- Why is the commit mark needed? Is it not enough that all pages are in the
  log?
- The power goes out during recovery itself. What happens at the next start?
- Why must the database file be safely on disk *before* the log is emptied?
