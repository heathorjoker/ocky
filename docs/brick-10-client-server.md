# Brick 10: Client and server over TCP

**Branch:** `Brick10` · **Code:** `server/`, `cmd/ocky/main.go` · **Status:** done ✅

## The problem

Only one program can use an ocky database: the one that opened its files. Two
shells on the same file at once would each have their own basket, buffer pool
and idea of the log, and would destroy each other's work.

Real databases solve this with **one server** that owns the files, and any
number of **clients** that talk to it over the network:

```mermaid
flowchart LR
  A["client 1<br/>(a shell)"] <-->|TCP| S
  B["client 2<br/>(a shell)"] <-->|TCP| S
  C["client 3<br/>(a program)"] <-->|TCP| S
  S["ocky server<br/>one session per client"] --> D[("ocky-tree.db<br/>ocky-tree.db-wal")]
```

Postgres listens on port 5432, MySQL on 3306, Redis on 6379. ocky will use
7070.

## The idea

Brick 9 already split the work into pieces that fit here:

| Piece | Before | Now |
|---|---|---|
| reading a line | shell | **client** |
| parsing and running it | `query.Session` | `query.Session`, **in the server**, one per client |
| printing results | shell | **client**, after they came over the network |

So the server is mostly a loop: accept a connection, give it a session, read
lines, run them, send back the results.

### The protocol

Both sides must agree on what bytes mean. ocky's protocol is plain text, so
you can even type it by hand with `nc`:

```
client → server:   set name alice; get name
server → client:   .OK
                   .alice
                   $
```

| Line starts with | Means |
|---|---|
| `.` | one line of output |
| `!12 ` | a mistake at column 12, then the message |
| `!` | an error, then the message |
| `$` | the end of the answer; `$*` when a transaction is open, `$bye` before the server hangs up |

## Plan

1. What a client and a server are, and the protocol ✅
2. The protocol in code: writing and reading answers ✅
3. The server: one goroutine and one session per connection ✅
4. The client: `ocky -connect host:7070`, and `ocky -serve :7070` ✅
5. Shutting down cleanly, and tests with many clients at once ✅

## Step 2: the protocol in code

Two functions, one for each side:

| Function | Used by | Does |
|---|---|---|
| `WriteAnswer` | server | output lines, then an error if any, then the end line |
| `ReadAnswer` | client | reads lines until the end line, and gives back the same answer |

What travels over the wire for `begin; set a 1; get a`:

```
.OK              ← begin
.OK              ← set a 1
.1               ← get a
$*               ← end of the answer; a transaction is open
```

And for a line with a mistake, `set a hello world`:

```
!12 unexpected "world" after SET; use quotes for text with spaces …
$
```

Nothing ran (the parser checks the whole line first), so there are no output
lines, only the error with its column, and the end.

### Things that could go wrong on a network

| Problem | What happens |
|---|---|
| a value contains a line break | it is sent as two output lines |
| a value starts with `.`, `!` or `$` | no problem: the sign is always added in front, so `..x` means the text `.x` |
| the other side sends nonsense | `ErrProtocol`, and the connection is closed |
| the other side sends one endless line | refused after 1 MB, so nobody can fill the server's RAM |
| the connection breaks in the middle | the reader notices the answer never ended |

## Step 3: the server

```mermaid
sequenceDiagram
  participant C as client
  participant S as server
  participant G as goroutine for this client
  C->>S: connect
  S->>G: start, with a new session
  loop until EXIT or the client leaves
    C->>G: one line
    G->>G: session.Run(line)
    G-->>C: answer, ending in $
  end
  G->>G: open transaction? roll it back
```

The main loop only **accepts** connections and starts a goroutine for each.
Everything else happens in that goroutine, so a slow client never holds up the
others.

Each goroutine has its own **session**, so each client has its own
transaction. The rules from brick 8 still apply across clients: one writer at a
time, and readers see only committed data.

### A client that vanishes

If a client's connection breaks while it has a transaction open, its goroutine
notices (the next read fails) and **rolls the transaction back**. Without that,
the writer lock would stay taken forever, and every other client's `set` would
wait for a client that will never come back.

### Tests worth reading

| Test | Shows |
|---|---|
| `TestServer` | a conversation, byte for byte, with the error column |
| `TestTwoClients` | Ben sees 100 while Anna's transaction is open, and 70 after her commit |
| `TestDisconnectRollsBack` | a client vanishes mid-transaction: its change is gone, and the next writer is not blocked |

## Step 4: the client, and two new ways to start ocky

| Start | Does |
|---|---|
| `ocky` | a shell on the database file, as before |
| `ocky -serve :7070` | opens the database and lets clients in; no shell |
| `ocky -connect localhost:7070` | a shell on a database served elsewhere |

Try it in two terminals:

```
terminal 1:  go run ./cmd/ocky -serve :7070
             ocky: serving on [::]:7070
             ocky: 127.0.0.1:56056 connected

terminal 2:  go run ./cmd/ocky -connect localhost:7070
             ocky> set city 'new york'; begin; set x 1
             OK
             OK
             OK
             ocky*> exit

terminal 1:  ocky: 127.0.0.1:56056 left with an open transaction: rolled back
```

### One shell, two ways to ask

The shell does not care where its answers come from. It hands each line to an
"asker" and prints the answer:

```mermaid
flowchart LR
  S["shell"] --> A{"asker"}
  A -->|"ocky"| L["local session<br/>in this program"]
  A -->|"ocky -connect"| C["client"] -->|TCP| R["server's session"]
```

Both give back the same kind of answer (lines, an error with its column, and
whether a transaction is open), so the prompt, the `*` and the `^` work the
same either way. A test runs the shell against a real server.

### A detour: Go 1.22.2 and macOS

The first program that used the network crashed at once with
`missing LC_UUID load command`. Recent macOS refuses programs without an id,
and the linker of Go 1.22.2 leaves it out when the network is used. Go 1.23
fixed it. `go.mod` now says `toolchain go1.23.10`, and the `go` command picks
that version by itself. The language stays at 1.22.

## Step 5: shutting down cleanly, and many clients at once

### Ctrl-C on the server

Before, Ctrl-C killed the server on the spot. Thanks to the log nothing was
lost, but the next start had to repair. Now the server stops in order:

```mermaid
flowchart LR
  A["Ctrl-C"] --> B["stop accepting<br/>new clients"]
  B --> C["close every connection:<br/>open transactions roll back"]
  C --> D["wait for every<br/>client's goroutine"]
  D --> E["close the database:<br/>last checkpoint"]
```

```
ocky: stopping: closing connections, rolling back open transactions
ocky: 127.0.0.1:56153 left with an open transaction: rolled back
ocky: stopped; the database is closed with a checkpoint
```

A commit that is already running finishes before its connection closes. So no
client ever gets `OK` for a change that was not saved, and no client gets an
error for a change that was.

The client then says: `the server closed the connection; an open transaction
was rolled back`.

### Twenty clients at once

`TestManyClients` connects 20 clients over real TCP connections:

- 15 move money between 10 accounts, each transfer a transaction
  (`begin; get; get`, then `set; set; commit`),
- 5 keep reading all accounts with `scan` and adding them up.

Every total every reader saw was exactly the starting total, and so was the
final one. Brick 8's rules hold across the network: one writer at a time, and
readers see whole transactions or nothing.

`TestShutdown` stops the server while one client has a transaction open and
another is waiting to write. After a restart, the committed change is there,
the uncommitted ones are not, and no repair was needed.

### What a real server would add

See [later ideas](later.md#a-real-server): passwords, encryption, a time
limit for idle transactions, and a limit on the number of clients.

## Choices

| Question | Plan | Why |
|---|---|---|
| Text or binary protocol? | text, one line per request | easy to read and to test by hand; Redis and SMTP do the same. Binary is faster to parse, but parsing is not the slow part here |
| How does the client know the answer is complete? | an end line starting with `$` | the client can never wait forever or mix up two answers |
| One thread per client? | one goroutine per connection | goroutines are cheap; Postgres uses a whole process per connection |
| A client disappears mid-transaction | its transaction is rolled back | otherwise it would block every writer forever |
| Passwords, encryption | not yet | see [later ideas](later.md) |

## Questions to think about

- Why must the server roll back the transaction of a client that disconnects?
- Two clients run `begin` one after the other. What does the second one see?
- Why is the `$` end line needed, if the server could just stop sending?
