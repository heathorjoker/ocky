# Brick 1: In-memory key-value store

**Branch:** `Brick1` · **Code:** `store/store.go`, `cmd/ocky/main.go`

## The idea

At its core, a database is a **key-value map**: give it a key (`"name"`) and
a value (`"alice"`), and later get the value back by key. Everything else
(disk storage, indexes, SQL, networking) is built on top of that idea.

Brick 1 is a plain Go `map[string]string` behind a small API (`Set`, `Get`,
`Delete`, `Len`, later `Keys`), plus an interactive shell to type commands
into.

## Engine vs interface

The `store` package knows nothing about the shell. The shell calls
`store.Set` and `store.Get`. Later, a TCP server or a SQL layer will call the
same functions.

Real databases are split the same way: a **storage engine** at the bottom
(keeps the data) and a **query layer** on top (understands what the user
asked for). MySQL can even swap storage engines (InnoDB, MyISAM) under the
same SQL layer.

## Concurrency: the mutex

A Go map is not safe for concurrent writes. Two goroutines writing at once
can corrupt it, and Go deliberately crashes with
`fatal error: concurrent map writes`.

The fix is a lock. `Store` holds a `sync.RWMutex` named `mu`:

| Method | Meaning |
|---|---|
| `Lock()` | "I'm writing. Everyone else wait." One holder, no readers. |
| `Unlock()` | Done writing. |
| `RLock()` | "I'm only reading." Many readers together; writers wait. |
| `RUnlock()` | Done reading. |

**`mu` holds no data and does not magically protect `data`.** Go does not
link the two. Protection works only because every method follows the rule
"lock first, then touch `data`". Placing `mu` right above `data` in the
struct is a Go convention meaning "this lock guards the fields below".

The release must match the lock: `RLock` pairs with `RUnlock`, `Lock` with
`Unlock`. Mixing them crashes.

### `defer`

```go
s.mu.RLock()
defer s.mu.RUnlock()
```

`defer` schedules a call to run when the function returns, by any path:
normal return, early return, or panic. `Get` has two exits (found / not
found); without `defer` you must unlock before each one, and forgetting one
leaves the lock held forever. Everyone else then waits forever: a
**deadlock**.

Trade-off: with `defer` the lock is held until the function ends. For tiny
functions that is fine. For slow work, code sometimes unlocks by hand early.

### Granularity: one lock for everything

ocky uses a **global (coarse-grained) lock**: one lock for the whole
database. A write blocks everyone, even readers of unrelated keys. Readers
do not block each other.

That is fine while each operation takes ~100 ns. It hurts once operations
get slow (disk writes in brick 2) or long (transactions in brick 7).
How real databases fix it, from simplest to most advanced:

1. **Sharding / lock striping**: split the data into N maps, each with its
   own lock, and pick the map by hashing the key.
2. **Row-level locks**: one lock per row (MySQL InnoDB). Fine-grained, but
   bookkeeping costs memory and transactions can deadlock each other.
3. **MVCC (multi-version concurrency control)**: writers create new
   versions instead of overwriting; readers see a snapshot. Readers never
   block writers (Postgres, Oracle, CockroachDB).

## Go notes

### Receivers instead of `this` / `self`

```go
func (s *Store) Set(key, value string) {
     ^^^^^^^^^^ receiver
```

`s` plays the role of Java's `this` or Python's `self`, but you name it
yourself (convention: 1–2 letters of the type name). Fields are always
accessed explicitly as `s.data`; there is no implicit `this`.

- Leaving out just the name (`func (*Store) Hello()`) compiles, but then the
  method cannot touch any fields.
- Leaving out the whole receiver makes it a plain function, not a method.
  `New()` is a plain function because no `Store` exists yet when you call it.

### Pointer receivers

`*Store` means `s` is a pointer to the real Store. A value receiver
(`func (s Store)`) would get a **copy**: changes are lost, and the mutex
itself would be copied, so it would protect nothing. Types holding a mutex
always use pointer receivers.

### No classes

Go has no classes, inheritance or constructors. You declare a plain struct
and attach methods to it from outside. `New()` is just a function that, by
convention, builds and returns a `*Store`.

### Exported vs unexported

Capitalized names (`Store`, `Get`) are visible outside the package.
Lowercase names (`data`, `mu`) are private to it.

## Running it

```sh
go run ./cmd/ocky          # run directly
go build -o ocky ./cmd/ocky && ./ocky   # or build a binary
go test -race ./...        # tests, with the race detector
go test -v ./store         # verbose: each test name
```

`./...` means "this folder and every folder under it".

## The weakness that leads to brick 2

All data lives in RAM. Quit the program and it is gone.
