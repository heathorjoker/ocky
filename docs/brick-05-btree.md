# Brick 5: B+ tree

**Branch:** `Brick5` · **Status:** in progress

## Plan

Small steps; each one is explained first, then built, tested and committed.

1. What a B+ tree is and how a lookup walks it ✅
2. Node layout: a B+ tree node on a slotted page, records kept sorted by key
3. A tree of one leaf: `Get` and `Put` with binary search inside the page
4. Leaf split: a full leaf splits in two and a root node appears above them
5. Inner nodes: lookups walk down several levels; inner nodes split too, and
   the tree grows taller
6. The root page ID saved in the file, so the tree survives a restart
7. Delete
8. Range scans: walking the linked leaves in key order
9. The shell switches from the log store to the B+ tree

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
