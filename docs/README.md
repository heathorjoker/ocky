# ocky study notes

ocky is a database built from scratch, one small brick at a time, to learn
how databases work inside. These notes explain every concept as it was
introduced, why each design choice was made, and the questions that came up
along the way.

## How to use these notes

Read the bricks in order. Each one starts from the problem left by the
previous brick, so the "why" only makes sense in sequence. For each brick:

1. Read the notes.
2. Check out the matching branch (`git checkout Brick2`) and read the code.
3. Run it (`go run ./cmd/ocky`) and the tests (`go test -race ./...`).
4. Try the experiments listed at the end of the notes.

## Contents

| Brick | Notes | Branch | Big idea |
|---|---|---|---|
| 1 | [In-memory key-value store](brick-01-in-memory-kv.md) | `Brick1` | A database is a map behind an API; locks keep it safe |
| 2 | [Persistence](brick-02-persistence.md) | `Brick2` | Append every change to a file; replay it on startup |
| 3 | [Crash safety](brick-03-crash-safety.md) | `Brick3` | Checksums detect damage; recover torn tails, refuse the rest |
| 4 | [Pages](brick-04-pages.md) | `Brick4` | Fixed-size blocks you can jump to; slotted pages number the records inside |
| 5 | [B+ tree](brick-05-btree.md) | `Brick5` | A wide, shallow tree of pages finds any key in 3–4 reads |
| 6 | [Write-ahead log](brick-06-wal.md) | `Brick6` | Save every change in a log first, so a power cut can be repaired |
| 7 | [Buffer pool](brick-07-buffer-pool.md) | `Brick7` | Keep often-used pages in RAM, so most reads need no disk |
| 8 | [Transactions](brick-08-transactions.md) | `Brick8` | Several changes count together: all or nothing |
| 9 | [Query language](brick-09-query-language.md) | `Brick9` | Text becomes tokens, tokens become statements, statements run |
| 10 | [Client and server](brick-10-client-server.md) (in progress) | `Brick10` | One server owns the files; many clients talk to it over TCP |

- [Playground: B+ tree and write-ahead log](playground-tree-and-wal.md): insert records
  and watch the tree, the log and the file change. Cut the power and see the repair.
- [Glossary](glossary.md): every term, in one place.
- [Later ideas](later.md): things we deliberately postponed, and when they will matter.

## Roadmap

1. In-memory key-value store + shell ✅
2. Persistence (append-only log) ✅
3. Crash safety (checksums, recovery) ✅
4. Pages (fixed-size disk blocks, slotted pages) ✅
5. B+ tree on pages ✅
6. Write-ahead log ✅
7. Buffer pool ✅
8. Transactions ✅
9. Query language ✅
10. TCP client/server
