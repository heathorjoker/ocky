# Later ideas

Things deliberately postponed, with the reason and the moment they start to
matter.

## `ocky -repair`

A deliberate repair tool for mid-file corruption, which normal startup
refuses to touch:

- read-only view of the state up to the bad record, or
- skip bad records whose lengths are intact, rewrite the file, and list
  exactly what was dropped.

## "Stop at first bad record" policy

SQLite-style: treat the first invalid record as the end of the log and
start anyway. Makes sense once the log is a WAL on top of the real pages
(losing the WAL tail loses minutes of changes), not while the log is the
whole database.

## Compaction

Rewrite the log keeping only the latest value of each key. Dropped from the
roadmap because the WAL will be truncated at checkpoints instead; worth
revisiting as a side quest together with LSM trees.

## Copy-on-write B+ tree

LMDB/BoltDB style: never overwrite pages, write new copies up to the root.
No torn pages and no WAL needed, at the cost of more page writes per change.
A side quest after the update-in-place B+ tree works.

## Strict-recovery flag

Optionally refuse even torn tails and recover only when asked (`-recover`).
Default stays automatic, like Postgres and SQLite.

## Bigger replay buffer

`bufio.NewReaderSize(f, 1<<20)` would cut system calls 256×. Measure first.

## Finer-grained locking

The global lock is held during fsync, so writes serialize. Options: lock
striping, row locks, MVCC, group commit. See
[brick 1](brick-01-in-memory-kv.md#granularity-one-lock-for-everything).

## Overflow pages

Records bigger than a page, stored as a piece in the page plus a chain of
extra pages (SQLite) or a separate table (Postgres TOAST). Until then,
oversized records are refused.

## Zero-copy `Get`

`page.Get` copies the record out of the page. Returning a slice into the
page buffer saves the copy, but the caller must not keep it after the
buffer changes. Worth it once a buffer pool (brick 7) holds pages and
profiling shows the copies matter.

## Smarter hole reuse in pages

`Insert` compacts the whole page when the gap is too small. SQLite-style
alternatives: a free list of holes inside the page, reusing one that fits
before compacting; dropping trailing empty slots so the slot array shrinks.
Measure before bothering.

## `ockypage` for tree nodes

The dump tool shows the root's page number but not what is inside a B+ tree
node: it expects a plain slotted page without the 8-byte node header. Teach
it leaf and inner nodes, and perhaps draw the whole tree. Needed soon: since
brick 5, step 9, every file ocky writes is a tree, and the tool calls its
pages "not a slotted page".

## Free list

When two tree nodes merge, one page is left over and nothing points to it.
A free list in page 0 would remember such pages so that `Allocate` can hand
them out again instead of growing the file.

- **Why later:** it only wastes space. Reusing a page too early is worse: if
  the program is killed while something still points to it, the tree reads
  somebody else's records.
- **When:** once the WAL makes "merge and free the page" one step that either
  happens completely or not at all.

## A log that belongs to another database

If someone deletes `ocky-tree.db` but leaves `ocky-tree.db-wal`, the next
start makes a new, empty database file and copies the old log into it, so
old pages come back into a database where they do not belong. SQLite has the
same weakness. A fix: write the log's random id into page 0 at every
checkpoint, and refuse a log whose id does not match. (Brick 6, step 7)

## A real server

Brick 10's server trusts everyone who can reach its port. Before it faces a
real network it would need:

- **passwords** (or keys), checked when a client connects;
- **encryption** (TLS), so nobody on the way can read or change the traffic;
- **a time limit for idle transactions**: a client that runs `begin` and then
  does nothing blocks every writer until it disconnects;
- **a limit on clients**, so a flood of connections cannot use up the server.

Postgres has all four; its `idle_in_transaction_session_timeout` is the third.
