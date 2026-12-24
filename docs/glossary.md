# Glossary

**ACID**: the four promises of a transaction: Atomic (all or nothing), Consistent, Isolated (others see all of it or none), Durable (committed means saved). (Brick 8)

**Append-only log**: a file you only ever add to the end of. Never edited in
place. (Brick 2)

**B+ tree**: a wide, shallow, sorted tree where each node is one disk page,
values live only in leaves, and leaves are linked for range scans. Used by
SQLite, InnoDB, Postgres indexes. (Brick 5)

**B-tree**: like a B+ tree, but inner nodes hold values too. Smaller
fanout, no linked leaves. The name is often used loosely for B+ trees.
(Brick 5)

**Big-endian**: storing a multi-byte number most significant byte first:
5 as `00 00 00 05`. Little-endian is the reverse. (Brick 2)

**Bitcask**: Riak's storage engine; a log-structured store whose in-memory
map holds file offsets. (Brick 2)

**Buffer pool**: a cache of disk pages in RAM, managed by the database
itself. (Brick 7)

**Chained checksum**: each record's checksum continues from the previous
record's, so it vouches for the whole history. Used by the SQLite WAL.
(Brick 3)

**Checkpoint**: the moment a database has written all WAL changes into the
real pages, so the old WAL can be discarded. (Brick 2, later)

**Clock algorithm**: a cheap way to pick which page leaves a full buffer pool. A hand goes round the slots; a page used since the hand last passed gets a second chance, the first unused one leaves. (Brick 7)

**Coarse-grained (global) lock**: one lock for the whole database.
(Brick 1)

**Compaction**: rewriting stored data to squeeze out dead space. For a
log: drop overwritten and deleted values (Brick 2, postponed). For a
slotted page: slide live records together so the holes join the free gap
(Brick 4).

**Comparator**: the rule that says which of two keys comes first. ocky compares
raw bytes. (Brick 5)

**Copy-on-write (CoW) B+ tree**: a B+ tree that never overwrites pages;
a change writes new copies of the page and every page above it, then
switches the root. LMDB, BoltDB. (Brick 4)

**Crash image**: the files as a power cut at one moment could leave them, with unsynced writes lost, reordered or torn. ocky's tests make hundreds and restart from each. (Brick 6)

**CRC32 / CRC32-C**: a 4-byte checksum that catches all single-bit flips and
error bursts up to 32 bits. C = Castagnoli variant, hardware accelerated.
(Brick 3)

**Deadlock**: everyone waits forever for a lock no one will release.
(Brick 1)

**`defer`**: Go statement that runs a call when the surrounding function
returns, by any path. (Brick 1)

**Doublewrite buffer**: InnoDB's torn-page defence: write each page to a
scratch area first, then to its real place. (Brick 4)

**Durability**: once a write is confirmed, it survives crashes. Achieved
with fsync. (Brick 2)

**Empty slot**: a slot set to `(0, 0)` after its record is deleted. It
stays so other slot numbers do not shift; a later insert reuses it.
(Brick 4)

**EOF**: end of file. In Go, signalled by the `io.EOF` error value.
(Brick 2)

**Executor**: the part of a query language that runs parsed statements on the database. ocky's is `query.Session`. (Brick 9)

**Fanout**: how many children an inner node has. ~170 for 4 KB pages with
small keys; the tree's height grows with log base fanout of its size.
(Brick 5)

**Fragmentation**: free space split into pieces too small to use, though
their total would be enough. (Brick 4)

**Free space map**: a small structure listing how much room each page has,
so inserts find a page without checking them all. Postgres. (Brick 4)

**fsck**: file system check. `fsck -n` only reports problems; plain
`fsck` repairs them. The model for looking vs repairing. (Brick 4)

**fsync**: system call that waits until written bytes are physically on
disk. (Brick 2)

**Full page write**: Postgres logging a page's entire image to the WAL on
its first change after a checkpoint, to repair torn pages. (Brick 4)

**Full scan**: reading every page to find matching records, used when no
index can answer the question. (Brick 4)

**Graceful shutdown**: stopping a server in order: no new clients, close connections (rolling back their transactions), wait, then close the database. (Brick 10)

**Group commit**: batching many writes into one fsync. (Brick 2)

**Heap (table)**: records stored in no particular order, each in any page
with room. Postgres tables. Unrelated to the heap data structure. (Brick 4)

**Height (of a tree)**: the number of levels from root to leaves, so the
number of page reads per lookup. (Brick 5)

**Hit rate**: the share of page reads the buffer pool could answer from RAM. (Brick 7)

**Hole**: bytes in a page's record area left behind by a deleted record.
(Brick 4)

**Inner node**: a B+ tree node holding separator keys and child page IDs,
no values. Also called interior or internal node. (Brick 5)

**Isolation**: what one transaction can see of another that is still running. In ocky: nothing, until it commits. (Brick 8)

**Leaf**: a bottom node of a B+ tree; holds the actual key → value
records, sorted, and a link to the next leaf. (Brick 5)

**Length prefix**: storing a field's length before its bytes, so readers
count instead of searching for separators. (Brick 2)

**Lexer**: the first stage of a query language: cuts text into tokens such as words, strings and `;`. (Brick 9)

**Log-structured**: storage whose on-disk layout is a log; values have no
fixed home. (Brick 2)

**LSM tree**: Log-Structured Merge tree; write-optimized; sorted files
merged in the background. RocksDB, Cassandra. (Brick 2)

**Magic bytes**: fixed bytes at the start of a file identifying its format,
e.g. `OCKY`, `\x89PNG`. (Brick 3)

**mmap**: asking the OS to map a file into memory, loading pages on demand.
(Brick 2)

**Mutex / RWMutex**: a lock. RW allows many readers or one writer.
(Brick 1)

**MVCC**: multi-version concurrency control; readers see snapshots, writers
create new versions. (Brick 1)

**Node header**: the 8 bytes in front of a B+ tree node: leaf or inner, plus one
page ID (next leaf, or leftmost child). (Brick 5)

**`O_APPEND`**: file flag that forces every write to the end of the file.
(Brick 2)

**Overflow page**: a page holding part of a value too big for one page.
(Brick 4)

**Page**: a fixed-size block of a database file (4 KB in ocky). (Brick 4)

**Page ID**: a page's number; its file offset is `id × page size`.
(Brick 4)

**Page split**: when a B+ tree page is full, half its records move to a
new page and the parent gets an entry for it. (Brick 4, built in brick 5)

**Page table**: the map in a buffer pool from page number to the slot that holds it. (Brick 7)

**Pager**: the component that reads and writes pages by ID. (Brick 4)

**Parser**: turns tokens into statements, and reports mistakes with their position. ocky's is hand-written recursive descent. (Brick 9)

**pread / pwrite (`ReadAt` / `WriteAt`)**: read or write at an absolute
file offset without moving a shared cursor. (Brick 4)

**Protocol**: the agreement on what bytes mean between a client and a server. ocky's is text lines: `.` output, `!` error, `$` end. (Brick 10)

**Range scan**: reading all keys between two bounds in order; in a B+ tree,
find the first key, then walk the linked leaves. (Brick 5)

**Read-only open**: opening a file so nothing can change it (`O_RDONLY`).
Used by inspection tools so looking never repairs or alters the file.
(Brick 4)

**Readahead**: the OS prefetching the next part of a file during sequential
reads. (Brick 2)

**Record ID (RID, Postgres `ctid`)**: a record's physical address, a
(page ID, slot number) pair. (Brick 4)

**Recursive descent**: writing a parser as one small function per grammar rule, each calling the others. (Brick 9)

**Replay**: reading a log from the start and redoing each change to rebuild
state. (Brick 2)

**Rollback**: ending a transaction by throwing all its changes away. (Brick 8)

**Root**: the top node of a tree; every lookup starts there. (Brick 5)

**Salt**: a random value per log generation, stored in every record so
leftovers from older generations are recognized. (Brick 3)

**Secondary index**: an extra B+ tree sorted by a non-key field, pointing
back to the records. Created with `CREATE INDEX`. (Brick 4, built later)

**Sector**: the smallest unit a disk writes all-or-nothing (512 B or 4 KB).
(Brick 4)

**Separator key**: a key in an inner node that divides its children's key
ranges: keys below it go left, keys from it upward go right. (Brick 5)

**Session**: the server-side state of one client, above all whether it has a transaction open. (Bricks 9 and 10)

**Slot**: a fixed-size `(offset, length)` entry at the front of a slotted
page saying where one record sits; its number is part of the record ID.
(Brick 4)

**Slotted page**: a page layout with a slot array pointing to
variable-size records inside the page. (Brick 4)

**Storage engine**: the bottom layer of a database that stores and
retrieves data. (Brick 1)

**TOAST**: Postgres's scheme for values too big for a page: stored
compressed or in a separate table, with a pointer left in the page.
(Brick 4)

**Token**: one piece of query text: a word, a quoted string, `;` or the end. (Brick 9)

**Torn page**: a page overwritten partially by a crash: half old, half new.
(Brick 4)

**Torn write / torn record**: a write cut off partway, usually by a crash.
(Brick 2–3)

**Transaction**: several changes that count together: all or nothing. (Brick 8)

**Update-in-place**: storage where each value has a fixed home that gets
overwritten. B+ trees. (Brick 2)

**WAL (write-ahead log)**: a log written before the real data structure is
changed, used for crash recovery. (Brick 2, used from brick 5)
