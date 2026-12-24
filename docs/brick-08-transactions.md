# Brick 8: Transactions

**Branch:** `Brick8` · **Code:** `store/tx.go`, `store/treestore.go`, `cmd/ocky/main.go` · **Status:** in progress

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
2. Begin, commit, rollback: one basket for the whole transaction, one ✓
3. Isolation: one writer at a time, and readers see only committed data
4. Shell commands `begin`, `commit`, `rollback`
5. Crash tests: half a transaction never shows; and one fsync for many changes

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
