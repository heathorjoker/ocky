# Brick 8: Transactions

**Branch:** `Brick8` · **Code:** `store/tx.go`, `store/treestore.go`, `cmd/ocky/main.go` · **Status:** done ✅

## The problem

Moving money from Anna to Ben is two changes:

```
set anna 70      (was 100)
set ben  80      (was 50)
```

Each `set` is safe on its own since brick 6. But if the power goes out between
the two, Anna has lost 30 and Ben never got it. The database is "correct" page
by page, and wrong as a whole.

A **transaction** groups changes: either all of them happen, or none.

## The idea

```
begin
set anna 70
set ben 80
commit          ← both, or (after a crash or rollback) neither
```

ocky already has everything it needs. A basket collects the pages of one
change, and the log makes them count only with a ✓. A transaction is simply a
**longer basket**: it stays open across several commands, and gets one ✓ at
`commit`. `rollback` throws the basket away.

```mermaid
flowchart LR
  A["begin"] --> B["set anna 70"]
  B --> C["set ben 80"]
  C --> D{"commit or<br/>rollback?"}
  D -->|commit| E[("log: pages of both + one ✓")]
  D -->|rollback| F["basket thrown away"]
```

### ACID, the four promises

| Letter | Promise | In ocky |
|---|---|---|
| **A**tomic | all or nothing | one basket, one ✓ (this brick) |
| **C**onsistent | rules hold before and after | the tree stays a valid tree |
| **I**solated | others don't see half a transaction | readers see only committed data (this brick) |
| **D**urable | committed means saved | fsync before `OK` (brick 6) |

## Plan

1. What a transaction is ✅
2. Begin, commit, rollback: one basket for the whole transaction, one ✓ ✅
3. Isolation: one writer at a time, and readers see only committed data ✅
4. Shell commands `begin`, `commit`, `rollback` ✅
5. Crash tests: half a transaction never shows; and one fsync for many changes ✅

## Step 2: begin, commit, rollback

A transaction (`Tx`) is a basket that stays open:

| Call | What happens |
|---|---|
| `Begin` | a new, empty basket; other writers wait |
| `Set`, `Delete` | pages change, **in the basket only** |
| `Get`, `Scan` inside it | read through the basket, so the transaction sees its own changes |
| `Commit` | all pages of the basket, one ✓, **one fsync** |
| `Rollback` | the basket is thrown away; nothing ever reached the disk |

A single `set` in the shell is now simply a transaction with one change.

### Errors inside a transaction

| Error | The transaction… |
|---|---|
| key not found (`del`) | goes on: nothing was changed |
| record too large | goes on: refused before anything was changed |
| anything else, such as a read error halfway through a split | is **failed**: only `rollback` works, since the basket may hold half a change |

Postgres behaves the same way: after an error in a transaction, it answers
"current transaction is aborted" until you roll back.

### For now: everyone waits

In this step a transaction holds the whole database while it runs. Other
writers **and readers** wait until it commits or rolls back. Step 3 lets
readers through.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestTxRollback` | 200 records that split pages, then a rollback: as if nothing happened |
| `TestTxCrash` | files copied in the middle of a transaction: none of it; copied after commit: all of it |
| `TestTxErrors` | "not found" and "too large" don't end the transaction |

## Step 3: isolation

Now there are two locks with different jobs:

| Lock | Held by | For how long | Who waits |
|---|---|---|---|
| **writer** | the running transaction | from `begin` to `commit`/`rollback` | other writers |
| **committed state** | a commit, alone | only while writing the log and switching over | readers, for that moment |

```
writer A:  begin ─── set ─── set ─── commit ┐
reader B:  get anna → 100 (old)   get anna → 70 (new)
                                      ▲
                          switch happens here, all at once
```

Readers never look into the basket. They read through a tree on the committed
state, so they see the database as it was before the transaction, until the
moment of the commit, and then all of it.

### What isolation level is this?

Databases name levels by what can go wrong. ocky's:

| Problem | Can it happen? |
|---|---|
| seeing changes that were never committed ("dirty read") | no |
| seeing half of a transaction | no |
| two `get`s outside a transaction giving different answers, because a commit happened in between | yes |

The last one is normal; inside a transaction it cannot happen, because only one
writer runs. Postgres calls its default "read committed": the same as ocky's
readers.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestTxReadersDontWait` | a reader gets the old value at once while a transaction runs; a second writer waits |
| `TestTxTransfers` | 150 transfers between 10 accounts while three readers keep adding them up: the total never changes |

## Step 4: in the shell

```
ocky> set anna 100
OK
ocky> begin
OK
ocky*> set anna 70
OK
ocky*> set ben 80
OK
ocky*> get anna
70
ocky*> rollback
OK
ocky> get anna
100
ocky> get ben
(nil)
```

- The `*` in `ocky*>` means a transaction is open.
- Inside it, `get`, `keys` and `count` see the transaction's own changes.
- Each `OK` inside a transaction only means "done in RAM". The `OK` after
  `commit` is the one that means "saved".
- `exit` (or Ctrl-D) with an open transaction rolls it back and says so.
  Nothing is ever committed by accident.

The shell's commands are tested now too (`cmd/ocky/main_test.go`): a script of
commands in, the exact output compared.

## Step 5: crash tests, and the speed bonus

### Half a transaction never shows

The pretend disk from brick 6 now runs transactions of 1 to 12 changes each.
About 130 power cuts per run, three runs: after every restart, each
transaction is there **completely or not at all**. Never 5 of its 12 changes.

That needed no new code. A transaction is one basket, and the log only counts a
basket with a ✓ behind it.

### One fsync for many changes

Each commit waits once for the disk. So 100 `set`s:

| | Time for 100 `set`s | fsyncs |
|---|---|---|
| each its own transaction | 465 ms | 100 |
| all in one transaction | 7.3 ms | 1 |

**64 times faster.** Waiting for the disk is by far the most expensive part of
a change (about 4.6 ms each on this Mac), so the fewer waits, the better. This
is why bulk loads in every database go into one big transaction.

## Choices

| Question | Plan | Why |
|---|---|---|
| How many writers at once? | one; others wait | simple and correct, like SQLite |
| What do readers see during a transaction? | the last committed state | no half-done transactions, no waiting for the writer |
| Where do uncommitted pages live? | the basket, in RAM | nothing reaches disk before `commit` |
| How big can a transaction be? | as big as RAM allows | a bigger one would need pages written to the log before commit |
| After an error inside a transaction? | "not found" and "too large" are fine; anything else ends it | after a half-done change, only `rollback` is safe |

## Questions to think about

- Why does a transaction of 100 `set`s need only one fsync?
- Ben reads his balance while Anna's transaction is running. What does he see?
- What would two writers at the same time need, that ocky doesn't have?
