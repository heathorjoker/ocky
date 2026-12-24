# Brick 9: Query language

**Branch:** `Brick9` · **Code:** `query/`, `cmd/ocky/main.go` · **Status:** done ✅

## The problem

The shell has understood commands since brick 1 by cutting each line at spaces:
the first word is the command, the second the key, and the rest the value.
That has been enough, but it is not a language:

- A key with a space in it is impossible.
- One line holds exactly one command.
- Errors only say "usage: …", never *where* the mistake is.
- `keys a b`: is `b` the end, or a second start? You need to remember the order.
- The code that understands a command and the code that runs it are mixed up,
  so a network server (brick 10) could not reuse it.

## The idea

Every database with a query language, from SQLite to Postgres, handles a query
in the same three stages:

```mermaid
flowchart LR
  A["text<br/>SET 'my key' 'hello world'; GET 'my key'"] --> B["1. lexer<br/>cuts it into tokens"]
  B --> C["2. parser<br/>builds statements"]
  C --> D["3. executor<br/>runs them on the database"]
  D --> E["results<br/>OK, hello world"]
```

| Stage | Input | Output | Knows about the database? |
|---|---|---|---|
| lexer | characters | tokens: words, strings, `;` | no |
| parser | tokens | statements, such as "SET, key=my key, value=hello world" | no |
| executor | statements | results | yes |

Keeping them apart means each one is small and can be tested alone, and brick
10 can put a network between the parser and the shell.

## The language

```
SET key value            store a value
GET key                  print a value
DEL key                  delete a key
KEYS [FROM a] [TO b] [LIMIT n]   list keys, from a (included) to b (not)
SCAN [FROM a] [TO b] [LIMIT n]   the same, with values
COUNT [FROM a] [TO b]    count keys
BEGIN | COMMIT | ROLLBACK
STATS | HELP | EXIT
```

- Keywords can be written in any case: `set`, `SET`, `Set`.
- A key or value is a single word, or text in quotes: `'hello world'`,
  `"it's"`. Inside quotes, a doubled quote stands for itself: `'it''s'`.
- Several statements go on one line, separated by `;`.

## Plan

1. What a query language is, and the three stages ✅
2. The lexer: words, quoted strings and `;`, each with its position ✅
3. The parser: statements out of tokens, with errors that say where ✅
4. The executor: runs statements on the database, in or outside a
   transaction, and returns results instead of printing them ✅
5. The shell uses all three, and points at mistakes with `^` ✅

## Step 2: the lexer

The lexer reads characters from left to right and cuts them into **tokens**.
It knows only four kinds:

| Kind | Looks like | Example |
|---|---|---|
| word | anything up to the next space, quote or `;` | `SET`, `alice`, `a-b.c` |
| string | text in `'…'` or `"…"` | `'hello world'` becomes `hello world` |
| `;` | a semicolon | separates statements |
| end | the end of the text | always the last token |

```
SET 'my key' "it's" ; GET x
└┬┘ └──┬───┘ └─┬──┘ ┬ └┬┘ ┬
word string string  ; word word  end
 0    4      13    20  22 26
```

Each token remembers its **position**, the column where it starts. The lexer
does not need it, but the parser does: when something is wrong, it can point
at the exact place.

### Quotes inside quotes

Write the quote twice: `'it''s'` is the string `it's`. Or use the other kind:
`"it's"`. SQL works the same way.

### What the lexer does not know

Whether `set` is a command or a key. In `GET set`, it is a key. The lexer
calls both "word", and the parser decides from where the word stands. That way
no word is forbidden as a key.

The only mistake the lexer itself can find is a quote that never closes:

```
set a 'oops
      ^ this ' is never closed
```

## Step 3: the parser

The parser takes tokens from the front, one grammar rule at a time. Written as
rules, the whole language is short:

```
statements := statement { ";" statement }
statement  := SET text text
            | GET text | DEL text
            | KEYS range | SCAN range | COUNT range
            | BEGIN | COMMIT | ROLLBACK | STATS | HELP | EXIT
range      := { FROM text | TO text | LIMIT number }
text       := word | string
```

Each rule becomes one small function that calls the others: `statement`
calls `text` twice for `SET`, `rangeClauses` for `KEYS`. This is called
**recursive descent**, and SQLite's and Go's own parsers work the same way.

The result is a list of **statements**, plain data with no text left:

```
"SET 'my key' 'hello world'; GET 'my key'"
        ↓
[ Set{Key: "my key", Value: "hello world"},  Get{Key: "my key"} ]
```

### Errors that say where

Every token knows its column, so every error can point at it:

| Input | Error |
|---|---|
| `sett a 1` | at column 1: unknown command "sett" |
| `set a` | at column 6: expected a value after the key |
| `set a hello world` | at column 13: unexpected "world" after SET; use quotes for text with spaces |
| `keys from a from b` | at column 13: FROM is given twice |
| `keys limit 0` | at column 12: expected a whole number above 0 after LIMIT |

The `FROM`, `TO` and `LIMIT` clauses can come in any order, but each only once.
Keywords are recognised only where they can stand, so `GET from` simply looks
up the key `from`.

## Step 4: the executor

A **session** runs statements for one user. It remembers one thing: whether a
transaction is open.

| Statement | Outside a transaction | Inside one |
|---|---|---|
| `SET`, `DEL` | a transaction of its own: saved at once | goes into the open transaction |
| `GET`, `KEYS`, `SCAN`, `COUNT` | the committed state | sees the transaction's own changes |
| `BEGIN` | opens one | error: already open |
| `COMMIT`, `ROLLBACK` | error: none open | ends it |

It returns **results**, not text:

| Result | Example | Printed as |
|---|---|---|
| OK | `SET` | `OK` |
| value | `GET alice` | `oslo` |
| nil | `GET nobody` | `(nil)` |
| rows | `SCAN` | `bob = paris` per line |
| number | `COUNT` | `3` |

The shell turns these into text. In brick 10, a server will send them over the
network instead, and nothing here has to change.

### When does a line stop?

`Run` takes a whole line:

1. It parses **all** of it first. A mistake anywhere means nothing runs, not
   even the statements before it.
2. Then it runs the statements in order and stops at the first one that fails,
   returning the results so far.

So `set a 1; set b` changes nothing (a mistake in the text), while
`begin; set a 1; begin` runs two statements and then reports "already open".

## Step 5: the shell speaks the language

The shell no longer understands anything itself. It reads a line, hands it to
a session, and prints the results:

```
ocky> set greeting hello world
                         ^ unexpected "world" after SET; use quotes for text with spaces, or ; between statements
ocky> set greeting 'hello world'; scan
OK
greeting = hello world
ocky> BEGIN; set a 1; set b 2; COMMIT
OK
OK
OK
OK
ocky> sett x 1
      ^ unknown command "sett"; type HELP
```

The `^` stands right under the mistake, because every error carries the column
of its token.

### What changed for you

| Before | Now |
|---|---|
| `set greeting hello world` | `set greeting 'hello world'` (quotes for spaces) |
| `keys a b` | `keys from a to b` |
| one command per line | several, with `;` |
| — | `SCAN` shows values; `LIMIT n`; `COUNT FROM a TO b` |

The shell's own code shrank from about 200 lines to 60. Everything it used to
do now lives in `query`, ready for brick 10's server.

## Choices

| Question | Plan | Why |
|---|---|---|
| Write it by hand or use a generator? | by hand, "recursive descent" | the language is small, and hand-written parsers give the best error messages; Postgres uses a generator, SQLite a hand-written lexer |
| Are keywords reserved? | no | `GET set` should find the key `set`; the parser knows where a keyword can be |
| Values with spaces? | quotes | the old "rest of the line" trick cannot work with `;` |
| Results | data (OK, a value, rows, a number), not text | the shell prints them; brick 10 sends them over the network |

## Questions to think about

- Why can the lexer not decide whether `set` is a keyword or a key?
- What should `SET a` (no value) say, and where should the `^` point?
- Why is `SET a 1; GET a` on one line useful inside a transaction?
