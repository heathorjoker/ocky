# Brick 5: B+ tree

**Branch:** `Brick5` · **Code:** `btree/tree.go`, `btree/split.go`, `btree/delete.go`, `btree/scan.go`, `btree/node.go`, `page/page.go`, `store/treestore.go` · **Status:** done

## Plan

Small steps; each one is explained first, then built, tested and committed.

1. What a B+ tree is and how a lookup walks it ✅
2. Node layout: a B+ tree node on a slotted page, records kept sorted by key ✅
3. A tree of one leaf: `Get` and `Put` with binary search inside the page ✅
4. Leaf split: a full leaf splits in two and a root node appears above them ✅
5. Inner nodes: lookups walk down several levels; inner nodes split too, and
   the tree grows taller ✅
6. The root page ID saved in the file, so the tree survives a restart ✅
7. Delete: nearly empty pages merge and the tree can shrink again ✅
8. Range scans: walking the linked leaves in key order ✅
9. The shell switches from the log store to the B+ tree ✅

Not in this brick: making page writes crash-safe. Until the log returns as
a WAL, a crash in the middle of a page write can tear a page (the checksum
will say so, but cannot repair it). That gets its own brick.

## The problem

Brick 4 gives us pages and records inside pages, addressed by (page, slot).
But nothing answers **"where is key `alice`?"** The only option is a full
scan: read every page, look at every record. A million pages is a million
disk reads for one lookup.

What we want: find any key in a handful of page reads, and still allow
inserts and deletes anywhere.

### Why not just keep everything sorted?

If all records were sorted by key across pages, binary search over the
pages would find a key in log₂(pages) reads: about 20 for a million pages.
Two problems:

- **Inserts.** Adding `bob` in the middle means shifting everything after
  it, across every later page. Unusable.
- **20 reads is still a lot**, when each read can be a disk seek.

A B+ tree keeps the sorting but breaks it into pieces that can grow
independently, and cuts the reads to 3 or 4.

## What a B+ tree looks like

```
                          ┌──────────────────────┐
              root        │   [ dave | kate ]    │        page 9
                          └──┬───────┬────────┬──┘
                   < dave    │       │        │   ≥ kate
              ┌──────────────┘   dave..kate   └───────────────┐
              ▼                     ▼                         ▼
   ┌─────────────────────┐ ┌─────────────────────┐ ┌─────────────────────┐
   │ alice bob carol     │→│ dave erin gus       │→│ kate lena mia       │
   └─────────────────────┘ └─────────────────────┘ └─────────────────────┘
          page 2                  page 5                  page 7
          leaves: the actual key → value records, sorted, linked left to right
```

- **Every node is one page.** Pointers between nodes are page IDs.
- **Leaves** hold the real records (`alice → rome`), sorted by key. Each
  leaf also points to the next leaf.
- **Inner nodes** (here only the root) hold **separator keys** and child
  page IDs. They hold no values; they are signposts.
- `[ dave | kate ]` with three children means: keys below `dave` are in the
  left child, `dave` up to (not including) `kate` in the middle one, `kate`
  and above in the right one.
- All leaves are at the same depth. The tree stays balanced by
  construction (step 4 shows how).

## Lookup: walking down

`Get("erin")`:

![Looking up erin: root page 9, then leaf page 5](img/btree-lookup.svg)

1. Read the root, page 9. `erin` is ≥ `dave` and < `kate`: go to the middle
   child, page 5.
2. Read page 5. It is a leaf: binary search its sorted keys, find `erin`,
   return its value.

Two page reads. Each step only reads **one** page per level, and inside the
page binary search over the sorted slots finds the right key or child.

`Get("zoe")`: root says ≥ `kate` → page 7 → not in the leaf → not found.
Also two reads: a missing key costs the same as a present one.

## Why so wide, not a binary tree?

A binary tree node has 1 key and 2 children. For a billion keys it is ~30
levels deep: 30 disk reads per lookup.

A B+ tree node is a whole 4 KB page and holds as many keys as fit. With
16-byte keys, an inner entry is ~16 B key + 4 B page ID + 4 B slot = 24 B,
so ~170 children per inner node. That number is the **fanout**.

| Levels | Leaves reachable | Records (≈100 per leaf) |
|---|---|---|
| 1 (just a leaf) | 1 | 100 |
| 2 | 170 | 17 thousand |
| 3 | 28,900 | 2.9 million |
| 4 | 4.9 million | 490 million |

Four page reads for half a billion records. And the top levels are tiny
(one root page, 170 pages below it), so in practice they stay cached in
RAM, and a lookup often costs **one** real disk read: the leaf.

The height grows with the logarithm of the size, base ~170. That is why
databases almost never have trees more than 4 or 5 levels deep.

## Why the "+"?

A plain **B-tree** stores values in inner nodes too. A **B+ tree** keeps
values only in the leaves, which gives:

- **Bigger fanout.** Inner nodes hold only keys and page IDs, so more fit
  per page, so the tree is shallower.
- **Range scans.** All records are in the leaves, sorted, and each leaf
  points to the next. `keys from bob to gus`: find `bob`, then walk right
  along the leaves. No climbing back up the tree.

SQLite tables and indexes, InnoDB, Postgres indexes, LMDB and BoltDB all use
B+ trees (often just called "B-trees").

## How it connects to brick 4

| Brick 4 piece | Role in the tree |
|---|---|
| pager | reads and writes nodes: one node = one page, child pointer = page ID |
| slotted page | the inside of a node: each record (leaf: key + value; inner: key + child page ID) in a slot |
| slots | kept **sorted by key**, so binary search works on slot numbers, while the record bytes stay wherever they landed |
| `ErrPageFull` | the signal to **split** the node (step 4) |

## Where the data lives: now and later

The page code from brick 4 exists and is tested, but the running database
does not use it yet. This is what changes:

```mermaid
flowchart LR
  subgraph now["Today (bricks 1-3)"]
    direction TB
    S1["shell: set / get"] --> M["map in RAM<br/>every key"]
    S1 -->|"every change"| L["log file<br/>append-only"]
    L -.->|"replay on open"| M
  end
  subgraph later["End of brick 5"]
    direction TB
    S2["shell: set / get"] --> T["B+ tree"]
    T --> P["pager"]
    P --> D["page file<br/>the real data"]
  end
  now ==> later
```

Three things that are easy to mix up:

| | What it holds | Shape on disk |
|---|---|---|
| **Log** | the history of changes | records back to back, any length |
| **Page file** | the current data | fixed 4 KB blocks |
| **Map** | the current data, in RAM only | not on disk |

The log is **not** stored in pages. And nothing waits for close: every
`set` is on disk before the shell prints `OK`.

### How real databases do it

The data lives in pages on disk. RAM holds copies of the pages used
recently, and the WAL is a separate append-only file.

```mermaid
sequenceDiagram
  participant U as User
  participant R as Page cache (RAM)
  participant W as WAL (disk)
  participant D as Data file (disk)
  U->>R: set name alice
  R->>W: append the change, wait for disk
  W-->>U: OK (safe now)
  Note over R,D: later, many pages at once
  R->>D: write the changed pages
  Note over W,D: after a crash, replay the WAL<br/>to redo what the data file missed
```

So the data can be far bigger than RAM, which a map can never allow.
Postgres, InnoDB and SQLite (in WAL mode) follow this general pattern.
Redis is the well-known exception: all data in RAM plus an optional
append-only file, very close to ocky today.

ocky gets there in pieces: pages and tree (brick 5), page cache (brick 6),
WAL (a later brick).

## Questions about splitting

### When does a page split?

Nothing is planned ahead. Insert tries, and if the page is full it splits.

![A full leaf splits in two and a root appears above](img/btree-leaf-split.svg)

A new tree is a single leaf, which is also the root. With small records,
about 200 fit in one page, so a small database has just one level.

### Is the page sorted after every insert?

It never becomes unsorted. Binary search finds the right position, and only
the small slot array shifts to make room. The record bytes go wherever
there is free space.

### Why are all leaves at the same depth?

Because the tree only grows at the top:

| Event | What happens | Depth |
|---|---|---|
| Insert into a leaf with room | the record goes in | unchanged |
| A node splits | the new page is a **sibling** on the same level | unchanged |
| The root splits | a new root appears **above** it | every leaf gets 1 deeper, together |

Nothing is ever added below a leaf, so no path can get longer than another.

### Worked example: 10, 20, 5, 6, 12, 23, 30, 40, 50, 60

Pretend that a node holds at most 3 keys. After the first six inserts:

```mermaid
flowchart TD
  R["10 | 20"]:::inner --> A["5 6"]:::leaf
  R --> B["10 12"]:::leaf
  R --> C["20 23"]:::leaf
  classDef inner fill:#dbeafe,stroke:#1f2937,color:#1f2937
  classDef leaf fill:#dcfce7,stroke:#1f2937,color:#1f2937
```

Inserting 60 splits a leaf, which overfills the root, so the root splits too:

```mermaid
flowchart TD
  R["30"]:::inner --> X["10 | 20"]:::inner
  R --> Y["50"]:::inner
  X --> A["5 6"]:::leaf
  X --> B["10 12"]:::leaf
  X --> C["20 23"]:::leaf
  Y --> D["30 40"]:::leaf
  Y --> E["50 60"]:::leaf
  classDef inner fill:#dbeafe,stroke:#1f2937,color:#1f2937
  classDef leaf fill:#dcfce7,stroke:#1f2937,color:#1f2937
```

(Leaves are also linked left to right, not drawn here.)

- A **leaf** split **copies** a key up: 50 stays in its leaf, because leaves
  keep every real record.
- An **inner** split **moves** a key up: 30 is only a signpost, so one copy
  is enough.

<!-- playground: btree -->

## Step 2: a node on a slotted page

A node is one page. Brick 4's slotted page already fits variable-size
records into a page, so a node is a slotted page plus a few things the
slotted page does not have:

1. **What kind of node it is.** A lookup has to know whether to stop
   (leaf) or keep walking down (inner).
2. **One extra page ID.** A leaf points to the next leaf (for range scans).
   An inner node with *n* separator keys has *n + 1* children, so one child
   has no key of its own: the leftmost one, for keys below the first
   separator.
3. **Slots in key order.** Binary search works on slot numbers, so slot 0
   must hold the smallest key, slot 1 the next, and so on.

### Layout

A small node header goes in front, and the slotted page uses the rest of
the page's usable bytes:

```
offset 0   type      1 byte    1 = leaf, 2 = inner
offset 1   reserved  3 bytes   zeros, room for flags later
offset 4   link      4 bytes   leaf: next leaf's page ID (0 = none)
                               inner: leftmost child's page ID
offset 8   slotted page (brick 4), 4084 bytes

┌──────┬──────┬────────┬───────────── slotted page ──────────────────────┐
│ type │ rsvd │  link  │ header │ slots (sorted by key) → │ ← records    │
└──────┴──────┴────────┴────────┴─────────────────────────┴──────────────┘
  1B     3B      4B
```

Page ID 0 is the pager's header page, so it can never be a leaf: 0 works
as "no next leaf".

### Records inside a node

```
leaf record:   ┌─────────┬─────┬───────┐
               │ key len │ key │ value │   value length = record length
               │   2B    │     │       │   − 2 − key length
               └─────────┴─────┴───────┘

inner record:  ┌─────────┬─────┬──────────┐
               │ key len │ key │ child ID │   child holds keys ≥ key
               │   2B    │     │    4B    │   (up to the next separator)
               └─────────┴─────┴──────────┘
```

So for the root drawn above, `[ dave | kate ]` with children 2, 5, 7:

```
link = 2 (keys < dave)
slot 0: "dave" → 5
slot 1: "kate" → 7
```

### Keeping slots sorted

Brick 4's `Insert` puts a record in the first empty slot, so slot order is
insertion order. A node needs the record in the slot that matches its key.
Two new methods on the slotted page:

- `InsertAt(i, rec)`: shift slots i, i+1, … one place right (4 bytes each,
  a small `copy`), then put the record's slot at i. The record bytes
  themselves do not move.
- `RemoveAt(i)`: delete the record and shift the later slots one place left,
  so no empty slots are left in the middle.

This changes what a slot number means. In brick 4 a slot number was a
stable record ID: (page, slot) always meant the same record. In a node,
inserting `bob` before `carol` moves `carol` from slot 1 to slot 2. That is
fine, because the tree finds records by **key**, never by (page, slot).
SQLite and Postgres index pages work the same way.

Nodes use only `InsertAt` and `RemoveAt`, never `Insert` and `Delete`, so
the "reuse the first empty slot" rule never breaks the order.

### Finding a key in a node

`search(key)` is a binary search over the slots. It answers two questions
at once: is the key here, and if not, which slot would it go in?

```
slots:  0 bob   1 dave   2 kate

search(dave)  → slot 1, found
search(carol) → slot 1, not found   (carol belongs where dave is now)
search(zoe)   → slot 3, not found   (after the last one)
```

In an inner node, `childFor(key)` turns that into a page to visit next: the
child of the last separator that is ≤ key, or the leftmost child if even
the first separator is bigger.

### Which key comes first?

Keys are compared as raw bytes, left to right, stopping at the first
difference (Go's `bytes.Compare`). Values are never compared.

| Compare | Result | Why |
|---|---|---|
| `dave`, `dan` | `dan` first | `n` is smaller than `v` |
| `dan`, `dana` | `dan` first | same so far, and shorter |
| `Bob`, `alice` | `Bob` first | capitals have smaller byte values |
| `10`, `9` | `10` first | as text, `1` is smaller than `9` |

Databases with typed columns use a comparator per type. ocky's keys are all
text until it gets a query language.

### How big can a record be?

A node must always have room for at least 4 records, so one record plus its
slot may use a quarter of it: 1,016 bytes for the record. Bigger ones get
`ErrRecordTooLarge`. (Storing them anyway needs overflow pages, see
[later ideas](later.md).)

**Why 4?** Splitting alone only needs 2. A higher number keeps the tree wide,
because keys are copied into inner nodes and huge keys would leave room for
only one or two per node. The number is one setting, `minRecordsPerNode`, and
the limit follows from it:

| `minRecordsPerNode` | Biggest record |
|---|---|
| 1 | not allowed: a split could fail (the code does not compile) |
| 2 | 2,036 bytes |
| **4** | **1,016 bytes** |
| 8 | 506 bytes |

It is fixed in the code on purpose. If it could change between runs, a file
could hold records that the next run thinks are too big.

### Design questions

- **Why not keep the extra page ID as a record?** It could be, for
  example, a slot with an empty key, which sorts first. But then every
  binary search has to skip it, and a leaf's next-leaf link is not a key
  at all. A fixed header field is simpler. SQLite does the same: its page
  header stores the node type and one extra child pointer (the rightmost,
  not the leftmost).
- **Why 2 bytes for the key length?** Keys must fit in a page anyway (no
  overflow pages yet), and every other length in the page is a uint16.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestInsertAtKeepsOrder` | records inserted in any order, slots stay sorted |
| `TestInnerExactBytes` | the exact bytes of the root `[ dave \| kate ]` |
| `TestChildFor` | which page each key is sent to |
| `TestByteOrder` | `10` before `9`, `Bob` before `alice` |
| `TestNodeThroughPager` | a node written to a file and read back still works |

There is no tree yet: nothing connects one node to another. That starts in
step 3.

## Step 3: a tree with one leaf

The first real tree. It has a single page, which is both leaf and root, but
`Put` and `Get` already work on a file instead of a map.

```mermaid
flowchart LR
  subgraph G["Get"]
    direction TB
    g1["read the leaf page"] --> g2["binary search"] --> g3["return the value"]
  end
  subgraph P["Put"]
    direction TB
    p1["read the leaf page<br/>into RAM"] --> p2["binary search"]
    p2 --> p3["key exists? remove<br/>the old record"]
    p3 --> p4["insert at the<br/>sorted slot"]
    p4 --> p5["write the page back"]
  end
```

### Why does a failed Put not damage the page?

`Put` changes a **copy** in RAM and writes it back only as the last step. If
the new record does not fit, `Put` returns the error before that step, so the
file still holds the old page. `TestFullLeaf` checks this with an update that
has already removed the old record from the copy.

### What it cannot do yet

- **Grow.** A full page gives `ErrPageFull`. Step 4 splits it.
- **Remember its root.** `Open` has to be told the root's page ID. Step 6
  stores it in page 0.
- **Survive a power cut by itself.** `Put` does not fsync; the caller
  decides when to call the pager's `Sync`.

## Step 4: splitting a full leaf

A full leaf no longer stops `Put`. It splits, and the tree grows its first
second level.

```mermaid
flowchart TD
  A["walk from the root<br/>to the right leaf"] --> B{"does the record fit<br/>in the leaf?"}
  B -->|yes| C["write the leaf"]
  B -->|no| D["put all records in order,<br/>cut them in two halves"]
  D --> E{"was the leaf<br/>the root?"}
  E -->|yes| F["make a new root<br/>above both halves"]
  E -->|no| G["add a separator<br/>to the parent"]
```

### What happens to the pages

41 records of 102 bytes, when 40 fit:

```
before:   page 1: key000 ... key039              (leaf and root)

after:              page 3: [ key020 ]           (new root)
                   /                  \
   page 1: key000..key019  →  page 2: key020..key040
```

- The **left half stays** in the old page, so nothing that points to it has
  to change.
- The **right half** gets a new page. Its first key is **copied** up as the
  separator; the record itself stays in the leaf.
- The **links** are fixed: old leaf → new leaf → whatever came after.

### Where to cut?

By bytes, not by number of records. One record of 1,000 bytes weighs as much
as ten of 100, so `cutEvenly` picks the place where the two halves are
closest in size. No record takes more than a quarter of a page, so both
halves always fit. (Since step 5 this is `cutLeaf` in `btree/split.go`.)

### In which order are the pages written?

The new page first, then the pages that point to it. Everything is prepared
in RAM before that, and if the parent has no room, `Put` fails before it
touches the file.

A split writes three pages, though, and a crash between two of those writes
can still lose records. Only a WAL can fix that, in a later brick.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestFirstSplit` | the 41st record: page 1, page 2 and the new root, page 3 |
| `TestRandomPuts` | 5,000 inserts and updates in random order match a map |
| `TestUpdateSplits` | a value that grows can split the page too |

`checkTree` is used by most of them. It walks the whole tree and checks the
rules: keys sorted, every key in its parent's range, all leaves equally
deep, links in order.

### What it could not do yet

The root did not split, so the tree stopped at two levels. With keys of 6
bytes that is 255 separators, or 256 leaves. Step 5 removes the limit.

## Step 5: the tree grows taller

When a leaf splits, its parent gets one more separator. If the parent is full,
it splits as well, and so on, all the way up if needed:

```mermaid
flowchart TD
  A["put the record<br/>in the leaf"] --> B{"does it fit?"}
  B -->|yes| C["done: write all<br/>changed pages"]
  B -->|no| D["split this node,<br/>get a separator"]
  D --> E{"was it<br/>the root?"}
  E -->|no| F["go one level up, with<br/>the separator as the record"]
  F --> B
  E -->|yes| G["make a new root<br/>above it"]
  G --> C
```

Most `Put`s stop at the first question. A split reaches the level above only
once in many inserts, and the root only very rarely.

### Splitting an inner node

The middle separator **moves** up. Neither half keeps it:

```
before:            [ bob | dave | gus | kate | pam ]      (too full)
children:          A     B      C     D      E     F

after:                         [ gus ]
                              /       \
              [ bob | dave ]             [ kate | pam ]
children:     A     B      C             D      E     F
```

Child D used to belong to `gus` (keys from `gus` up to `kate`). It becomes the
leftmost child of the right half, which needs no separator of its own.

| | Leaf split | Inner split |
|---|---|---|
| What goes up | a **copy** of the right half's first key | the middle separator itself |
| Why | the leaf must keep the real record | a signpost is needed only once |

### Testing with tiny pages

A 4 KB page needs thousands of records before the tree gets tall. So the tree
does not use the pager directly; it asks for anything that can read, write
and add pages (the `Pages` interface). The real one is the pager. Tests use
pages of 64 to 1,000 bytes kept in RAM, where a few hundred records make a
tree of four or more levels.

The same opening will be useful in brick 6: a page cache can sit between the
tree and the pager without the tree noticing.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestTallTree` | 600 keys in ascending, descending and random order; every rule checked after every single `Put` |
| `TestTallTreeRandomSizes` | keys and values of every allowed size, in five page sizes |
| `TestRootSplitMovesKeyUp` | the separator in the new root is in neither half |
| `TestTallTreeInFile` | three levels in a real file, closed and reopened |

### What it could not do yet

Forget the tree object and the root was lost: its page ID was only in RAM.
Step 6 stores it in page 0.

## Step 6: ocky remembers the root

Page 0 has a new field, the root's page ID, in bytes that were reserved for
it since brick 4:

```
page 0
┌────────────┬─────────┬───────────┬─────────┬───────┐
│ "OCKYPAGE" │ version │ page size │ root: 8 │ zeros │
└────────────┴─────────┴───────────┴─────────┴───────┘
  byte 0       8         12          16        20
```

Opening a tree now needs nothing but the file:

```mermaid
flowchart TD
  A["open the file,<br/>read page 0"] --> B{"root number?"}
  B -->|0| C["new tree: make one empty<br/>leaf, save it as the root"]
  B -->|"8, say"| D["page 8 is the root"]
```

Files from before this step have zeros there, which means "no tree yet", so
they still open.

### In which order are the pages written?

A split changes several pages, and the program can be killed between two of
the writes. The order decides what is left behind:

1. **The new pages.** Nothing points to them yet, so the old tree is whole.
2. **Page 0**, if there is a new root.
3. **The old pages, from the top down.** The parent learns about the new page
   before the full page gives up its right half.

```
kill it here →   after 1          after 2            after the leaf
tree sees        the old tree     both halves; the   the finished
                                  old leaf still     split
                                  has everything
```

The other way round, the leaf would give up half its records before anything
pointed to their new home. `TestStoppedHalfway` stops every `Put` after 0, 1,
2, … writes and checks that no older record is missing. With the wrong order
it fails.

Two things this does **not** solve, both left for the WAL:

- **A power cut.** The disk may save the writes in another order, or save only
  part of a page. If page 0 itself is torn, the file does not open.
- **Cleaning up.** After a stop in the middle, some records are in two pages.
  Reading is fine, but writing more could make the stale copies win.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestRootSurvivesReopen` (pager) | the root's number in bytes 16 to 20 of the file |
| `TestTallTreeInFile` | a three-level tree reopened from the file alone |
| `TestStoppedHalfway` | a `Put` killed after any write loses no older record |

## More questions and answers

### Is only one page in RAM at a time?

No. Pages are **read** one at a time, because ocky only learns which page
comes next by looking inside the current one. Several can stay in RAM
together. Until the page cache (brick 6), they are dropped after each
lookup.

### How does a lookup know which page is the root?

Its number is stored in page 0, which is always at the start of the file.
The root moves: it starts as the first leaf, and every root split puts a
new page on top. Page 0 is updated each time (step 6).

SQLite avoids this: its root stays on the same page, and a split moves the
root's contents to new pages instead.

### What if an updated value no longer fits?

```mermaid
flowchart TD
  A["update erin with a longer value"] --> B{"fits in the<br/>free gap?"}
  B -->|yes| C["write it there,<br/>old record becomes a hole"]
  B -->|no| D{"fits if the holes<br/>are counted?"}
  D -->|yes| E["compact the page,<br/>then write it"]
  D -->|no| F["split the page"]
```

The key did not change, so erin's place in the order stays the same. (The
write comes in step 3, the split in step 4.)

### Aren't writes slow if each one waits for the log?

The wait is the **fsync**: the disk confirming the data would survive a
power cut. The log keeps it small, one append instead of several whole
pages in different places.

Busy databases also share it. Writes that arrive while one fsync is running
queue up, and the next fsync covers all of them. This is **group commit**:

```mermaid
sequenceDiagram
  participant A as Asha
  participant B as Ben + Chen + Dia
  participant L as Log (disk)
  A->>L: fsync 1
  B->>B: arrive meanwhile, queue up
  L-->>A: OK
  B->>L: fsync 2, once for all three
  L-->>B: OK
```

ocky does one fsync per `set` today.

## Step 7: delete

Deleting starts like a lookup: walk to the leaf, then take the record out.
Most of the time that is all, and one page is written. The rest of this step
is about leaves that become nearly empty.

```mermaid
flowchart TD
  A["take the record<br/>out of the leaf"] --> B{"page less than<br/>a quarter full?"}
  B -->|no| C["done: write the<br/>changed pages"]
  B -->|yes| D{"does it fit together<br/>with a neighbor?"}
  D -->|no| C
  D -->|yes| E["merge the two, remove the<br/>sign between them"]
  E --> F["look at the parent,<br/>it lost a sign"]
  F --> B
```

### Merging is a split played backwards

```
before:            [ dave | kate ]
                  /       |       \
            [alice]    [dave]    [kate lena mia]
               2         5           7

after:             [ kate ]
                  /        \
        [alice dave]        [kate lena mia]
              2                  7              page 5 is not used any more
```

| | Split | Merge |
|---|---|---|
| Leaves | a copy of a key goes up | that sign is thrown away |
| Inner nodes | the middle sign moves up | the sign comes back down |
| Root | a new root on top | a root with one child is removed |

The last row is why all leaves stay equally deep: the tree grows and shrinks
only at the top.

### A deleted key can stay behind as a sign

Delete `kate` in the picture above and the leaf loses it, but the root still
says `[ kate ]`. That is fine. A sign only has to separate smaller keys from
bigger ones; it does not have to exist. A search for `kate` walks to the leaf
and correctly finds nothing.

### Design questions

- **Why merge below a quarter and not below half?** A split leaves two pages
  about half full. With a limit of half, deleting and adding the same key
  could merge and split the same pages again and again. `TestNoMergeSplitLoop`
  guards this.
- **What if the neighbors are too full to merge with?** Then the page stays
  nearly empty. Textbooks move some records over from the neighbor instead.
  That keeps every page at least half full, but costs more writes and changes
  signs in the parent. Postgres is even lazier than ocky: it only removes
  pages that are completely empty.
- **In which order are the pages written?** From the leaf up, the opposite of
  a split. First the surviving page gets all the records, then the parent
  stops pointing to the other one. A program killed in between loses nothing,
  apart from perhaps the key that was being deleted. As with a split, a file
  left halfway is safe to read but not to keep writing to, until the WAL.

### What it does not do yet

The page left over by a merge is never used again, so the file does not
shrink. That needs a list of free pages, see [later ideas](later.md).

### Tests worth reading

| Test | Shows |
|---|---|
| `TestDeletedKeyStaysAsSeparator` | a deleted key still works as a sign |
| `TestDeleteAll` | a tree of four or more levels shrinks back to one empty leaf |
| `TestRandomMix` | inserts, updates and deletes compared with a map |
| `TestDeleteStoppedHalfway` | a `Delete` killed after any write loses no other record |

## Step 8: range scans

"Give me every key from `bob` up to `kate`." The log and map cannot answer
that without looking at every key, because a map has no order. The tree can:
its leaves are sorted, and each one links to the next.

```mermaid
flowchart LR
  R["root<br/>dave · kate"] -->|"1. walk down<br/>to bob"| A
  A["leaf 2<br/>alice <b>bob</b>"] -->|"2. next leaf"| B["leaf 5<br/><b>dave erin gus</b>"]
  B -->|"3. next leaf"| C["leaf 7<br/>kate mia"]
  C -.->|"4. kate: stop"| D(["done"])
```

1. Walk down to the leaf where `bob` belongs, as in a lookup.
2. Binary search for the first key that is not smaller than `bob`.
3. Hand out records one by one; at the end of the leaf, follow its link.
4. Stop at the first key that is `kate` or bigger.

The inner nodes are needed only once, for the walk down. A hundred lookups in
a tree of four levels read 400 pages; a scan over the same hundred keys reads
four pages plus the other leaves that hold them.

### Design questions

- **Why is `kate` itself left out?** The range includes its start but not its
  end. Then ranges fit together without gaps or doubles: `a` to `h`, then `h`
  to `p`. Go's slices work the same way. (SQL's `BETWEEN` does include the end.)
- **What if `bob` does not exist?** Nothing special: the scan starts at the
  next bigger key.
- **How much memory does it take?** One page, however long the range is.
  Records go to the caller one at a time instead of in one big list.
- **What if the tree changes during a scan?** Not allowed for now: a split or
  merge could move records the scan has not reached yet. Real databases solve
  this with locks on pages or with snapshots.
- **What if a link is damaged?** Keys must keep going up. If they do not, the
  scan stops with `ErrCorruptNode` instead of walking in a circle forever.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestScan` | start and end that exist, that do not exist, or are left open |
| `TestScanRandomRanges` | 3,000 random ranges compared with a sorted list while the tree shrinks |
| `TestScanReadsFewPages` | one walk down, then one read per leaf |
| `TestScanDamagedLinks` | links in a circle are reported |

The two "stopped halfway" tests now scan as well: after an interrupted split
or merge, every older record still shows up exactly once.

## Step 9: the ocky program uses the tree

Until now only the tests used the tree. Now the `ocky` program does. The
commands stay the same; what happens behind them changes:

```mermaid
flowchart LR
  subgraph before["before"]
    direction TB
    S1["ocky program"] --> M["map in RAM<br/>answers reads"]
    S1 --> L[("log file<br/>one line per change")]
    L -.->|"replayed at startup"| M
  end
  subgraph now["now"]
    direction TB
    S2["ocky program"] --> T["TreeStore<br/>lock + fsync"] --> B["B+ tree"] --> P["pager"] --> F[("page file")]
  end
```

| | Log and map | B+ tree |
|---|---|---|
| Starting | replays every change ever made | reads page 0 and the root |
| RAM | all data must fit | a few pages at a time |
| `get` | a map lookup, no disk | one page per level |
| `set` | one append | rewrite a page, more when it splits |
| `keys b h` | not available | walk down once, follow the leaves |
| `count` | instant | reads every leaf |
| Power cut | safe | **not safe yet** |
| Biggest record | megabytes | about 1,000 bytes |

So the tree is not better at everything. The map was faster for reads because
it had everything in RAM. Brick 6 (buffer pool) gets much of that back by
keeping the most used pages in RAM.

### Design questions

- **Why does `count` read every leaf?** The tree does not keep a total. It
  could be stored in page 0, but then every insert would have to write page 0
  as well. Postgres has the same problem: `SELECT count(*)` reads the rows.
- **What if a write fails halfway, say on a full disk?** The tree may be left
  in the middle of a split, which is safe to read but not to change. So after
  the first failed write, `TreeStore` refuses all further ones. Restarting
  ocky lifts that; only the WAL can really repair it.
- **Why is the log code still there?** A WAL is a log of changes. Most of
  `store/log.go` will be needed again.

### A bug found on the way

The pager cuts an unfinished page off the end of the file when it opens one.
It did so **before** checking that the file was its own. Opening an old log
with the new program would have shortened the log first and complained after.
Now the first bytes are checked before anything is changed
(`TestOtherFilesAreNotCut`).

### Trying a crash for real

Besides the tests, the program was started eight times, given random `set`
commands and killed with `kill -9` in the middle. All 1,682 keys that had been
answered with `OK` were still there afterwards. This shows that a killed
program loses nothing, not that a power cut is safe.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestTreeStore` | set, overwrite, delete, close, reopen |
| `TestTreeStoreStopsAfterFailedWrite` | no more changes after a failed write |
| `TestTreeStoreRefusesLogFile` | an old log is refused and not changed |
| `TestTreeStoreConcurrent` | several goroutines reading and writing |
