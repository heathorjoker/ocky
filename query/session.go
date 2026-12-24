package query

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/store"
)

// ResultKind says what a statement gave back.
type ResultKind int

const (
	OK     ResultKind = iota // done
	Value                    // GET found a value
	Nil                      // GET or DEL found no such key
	Rows                     // KEYS or SCAN
	Number                   // COUNT
	Lines                    // STATS or HELP: text to show as it is
	Quit                     // EXIT
)

// Row is one key, and for SCAN its value.
type Row struct{ Key, Value string }

// Result is what one statement gave back: data, not text. The shell prints
// it; a server sends it over the network.
type Result struct {
	Kind   ResultKind
	Value  string
	Rows   []Row
	Values bool // Rows have values (SCAN)
	Number int
	Lines  []string
}

// Text returns the result as lines for a person to read.
func (r Result) Text() []string {
	switch r.Kind {
	case OK:
		return []string{"OK"}
	case Value:
		return []string{r.Value}
	case Nil:
		return []string{"(nil)"}
	case Number:
		return []string{strconv.Itoa(r.Number)}
	case Rows:
		if len(r.Rows) == 0 {
			return []string{"(empty)"}
		}
		lines := make([]string, len(r.Rows))
		for i, row := range r.Rows {
			lines[i] = row.Key
			if r.Values {
				lines[i] += " = " + row.Value
			}
		}
		return lines
	case Lines:
		return r.Lines
	}
	return nil
}

// HelpText lists the language.
var HelpText = []string{
	"statements (separate several with ;):",
	"  SET key value                  store a value",
	"  GET key                        print a value",
	"  DEL key                        delete a key",
	"  KEYS [FROM a] [TO b] [LIMIT n] list keys, from a (included) to b (not)",
	"  SCAN [FROM a] [TO b] [LIMIT n] the same, with values",
	"  COUNT [FROM a] [TO b]          count keys",
	"  BEGIN                          start a transaction",
	"  COMMIT                         make its changes count, all together",
	"  ROLLBACK                       throw its changes away",
	"  STATS                          what the buffer pool did",
	"  HELP                           this list",
	"  EXIT                           quit",
	"keywords can be lower case; quote keys and values with spaces: 'hello world'",
}

// ErrNoTx means COMMIT or ROLLBACK without BEGIN.
var ErrNoTx = errors.New("no transaction is open; use BEGIN first")

// ErrTxOpen means BEGIN while a transaction is open.
var ErrTxOpen = errors.New("a transaction is already open; COMMIT or ROLLBACK first")

// Session runs statements for one user of the database. It remembers whether
// a transaction is open: then changes go into it, and reads see them.
type Session struct {
	db *store.TreeStore
	tx *store.Tx // nil outside a transaction
}

// NewSession starts a session on db.
func NewSession(db *store.TreeStore) *Session { return &Session{db: db} }

// InTx reports whether a transaction is open.
func (s *Session) InTx() bool { return s.tx != nil }

// Close rolls back a transaction that is still open, and reports whether
// there was one.
func (s *Session) Close() bool {
	if s.tx == nil {
		return false
	}
	s.tx.Rollback()
	s.tx = nil
	return true
}

// Run parses text and runs its statements in order. It stops at the first
// error and returns the results up to there. A mistake in the text is found
// before anything runs.
func (s *Session) Run(text string) ([]Result, error) {
	stmts, err := Parse(text)
	if err != nil {
		return nil, err
	}
	var results []Result
	for _, stmt := range stmts {
		r, err := s.Exec(stmt)
		if err != nil {
			return results, err
		}
		results = append(results, r)
		if r.Kind == Quit {
			break
		}
	}
	return results, nil
}

// Exec runs one statement.
func (s *Session) Exec(stmt Statement) (Result, error) {
	switch st := stmt.(type) {
	case Set:
		return s.write(func(tx *store.Tx) error { return tx.Set(st.Key, st.Value) })
	case Del:
		return s.write(func(tx *store.Tx) error { return tx.Delete(st.Key) })
	case Get:
		var v string
		var err error
		if s.tx != nil {
			v, err = s.tx.Get(st.Key)
		} else {
			v, err = s.db.Get(st.Key)
		}
		if errors.Is(err, store.ErrNotFound) {
			return Result{Kind: Nil}, nil
		}
		return Result{Kind: Value, Value: v}, err
	case Keys:
		r := Result{Kind: Rows, Values: st.Values}
		err := s.scan(st.Range, func(k, v string) {
			row := Row{Key: k}
			if st.Values {
				row.Value = v
			}
			r.Rows = append(r.Rows, row)
		})
		return r, err
	case Count:
		r := Result{Kind: Number}
		err := s.scan(st.Range, func(_, _ string) { r.Number++ })
		return r, err
	case Begin:
		if s.tx != nil {
			return Result{}, ErrTxOpen
		}
		tx, err := s.db.Begin()
		s.tx = tx
		return Result{}, err
	case Commit, Rollback:
		if s.tx == nil {
			return Result{}, ErrNoTx
		}
		tx := s.tx
		s.tx = nil
		if _, ok := st.(Commit); ok {
			return Result{}, tx.Commit()
		}
		return Result{}, tx.Rollback()
	case Stats:
		p := s.db.PoolStats()
		return Result{Kind: Lines, Lines: []string{
			fmt.Sprintf("buffer pool: %d of %d pages in use (%d KB)", p.Pages, p.Size, p.Pages*pager.PageSize/1024),
			fmt.Sprintf("reads: %d from RAM, %d from disk (%.1f%% from RAM)", p.Hits, p.Misses, 100*p.HitRate()),
			fmt.Sprintf("pages that left to make room: %d", p.Evictions),
		}}, nil
	case Help:
		return Result{Kind: Lines, Lines: HelpText}, nil
	case Exit:
		return Result{Kind: Quit}, nil
	}
	return Result{}, fmt.Errorf("unknown statement %T", stmt)
}

// write runs one change inside the open transaction, or as a transaction of
// its own.
func (s *Session) write(change func(*store.Tx) error) (Result, error) {
	var err error
	if s.tx != nil {
		err = change(s.tx)
	} else {
		var tx *store.Tx
		if tx, err = s.db.Begin(); err == nil {
			if err = change(tx); err != nil {
				tx.Rollback()
			} else {
				err = tx.Commit()
			}
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return Result{Kind: Nil}, nil
	}
	return Result{}, err
}

// scan calls fn for the keys in r, as the session sees them.
func (s *Session) scan(r Range, fn func(key, value string)) error {
	n := 0
	each := func(k, v string) bool {
		fn(k, v)
		n++
		return r.Limit == 0 || n < r.Limit
	}
	if s.tx != nil {
		return s.tx.Scan(r.From, r.To, each)
	}
	return s.db.Scan(r.From, r.To, each)
}
