# Brick 7: Buffer pool

**Branch:** `Brick7` · **Code:** `pool/pool.go`, `wal/view.go` · **Status:** in progress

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
   number to slot, so a lookup is one step
3. Making room: when all slots are full, the **clock** algorithm picks a page
   that was not used recently
4. Changed pages go into the pool at commit, so reading them right after a
   `set` does not need the log
5. Counting hits and misses, and a `stats` command in the shell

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
