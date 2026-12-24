# Brick 9: Query language

**Branch:** `Brick9` · **Code:** `query/` · **Status:** in progress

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
2. The lexer: words, quoted strings and `;`, each with its position
3. The parser: statements out of tokens, with errors that say where
4. The executor: runs statements on the database, in or outside a
   transaction, and returns results instead of printing them
5. The shell uses all three, and points at mistakes with `^`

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
