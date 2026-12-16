---
tableOfContents: false
---
# Playground: B+ tree and write-ahead log

Insert records on the left and watch the tree, the log and the database file
change on the right. Pages are tiny here, so a few records are enough to make
them split.

<!-- playground: wal -->

## Things to try

1. **Insert one record.** Page 1 is full, so it splits. Watch where each
   changed page goes: first RAM, then the log. `OK` comes only after the
   commit mark ✓.
2. **Insert 10 records.** The log grows with every change. After 12 page
   copies a checkpoint moves the pages into the database file and the log
   starts again from empty.
3. **Cut the power in the middle of an insert.** Press Pause while the copies
   go into the log, then Cut the power. The unfinished change is thrown away,
   and the records from before are all there.
4. **Cut the power during a checkpoint.** One page in the file may be damaged.
   The log still has a good copy and repairs it.

## Three places, three jobs

| | Where | What it is for |
|---|---|---|
| Tree | RAM | fast to change, gone when the power is |
| Write-ahead log | disk | makes a change safe with one write at the end of a file |
| Database file | disk | the pages in their places, brought up to date now and then |

The rule that gives the log its name: a change is written to the log **ahead
of** the database file. So at any moment at least one of the two is complete.

## What is real and what is a plan

The tree works like ocky's code in [brick 5](brick-05-btree.md). **The log is
a plan:** ocky does not have a write-ahead log yet and writes straight into
the database file. This playground logs whole copies of changed pages, as
SQLite does. It is being built in [brick 6](brick-06-wal.md). Postgres mostly logs only what changed inside a page, which keeps
its log smaller.
