package query

import (
	"fmt"
	"strconv"
	"strings"
)

// Statement is one command of the language.
type Statement interface{ statement() }

// Set stores Value under Key.
type Set struct{ Key, Value string }

// Get looks up Key.
type Get struct{ Key string }

// Del deletes Key.
type Del struct{ Key string }

// Range is the part of KEYS, SCAN and COUNT that picks keys: from From
// (included) to To (not included). Empty means no limit on that side.
type Range struct {
	From, To string
	Limit    int // 0: no limit
}

// Keys lists keys; with Values, SCAN, also their values.
type Keys struct {
	Range
	Values bool
}

// Count counts keys.
type Count struct{ Range }

// The statements that take nothing.
type (
	Begin    struct{}
	Commit   struct{}
	Rollback struct{}
	Stats    struct{}
	Help     struct{}
	Exit     struct{}
)

func (Set) statement()      {}
func (Get) statement()      {}
func (Del) statement()      {}
func (Keys) statement()     {}
func (Count) statement()    {}
func (Begin) statement()    {}
func (Commit) statement()   {}
func (Rollback) statement() {}
func (Stats) statement()    {}
func (Help) statement()     {}
func (Exit) statement()     {}

// Parse turns text into statements. Empty statements, as in "a;;b", are
// skipped. The first mistake stops it, as an *Error with its position.
func Parse(text string) ([]Statement, error) {
	tokens, err := Lex(text)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens}
	var stmts []Statement
	for p.peek().Kind != End {
		if p.peek().Kind == Semi {
			p.next()
			continue
		}
		stmt, err := p.statement()
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, stmt)
	}
	return stmts, nil
}

// parser walks through the tokens. Each grammar rule is a method that takes
// the tokens it needs from the front: "recursive descent".
type parser struct {
	tokens []Token
	at     int
}

func (p *parser) peek() Token { return p.tokens[p.at] }

func (p *parser) next() Token {
	tok := p.tokens[p.at]
	if tok.Kind != End {
		p.at++
	}
	return tok
}

func errorAt(tok Token, format string, args ...any) error {
	return &Error{Pos: tok.Pos, Msg: fmt.Sprintf(format, args...)}
}

func describe(tok Token) string {
	switch tok.Kind {
	case Word:
		return fmt.Sprintf("%q", tok.Text)
	case String:
		return fmt.Sprintf("the string %q", tok.Text)
	}
	return tok.Kind.String()
}

// statement := command arguments (";" | end)
func (p *parser) statement() (Statement, error) {
	first := p.next()
	if first.Kind != Word {
		return nil, errorAt(first, "expected a command, found %s", describe(first))
	}
	cmd := strings.ToUpper(first.Text)
	var stmt Statement
	var err error
	switch cmd {
	case "SET":
		var s Set
		if s.Key, err = p.text("a key after SET"); err == nil {
			s.Value, err = p.text("a value after the key; use quotes for text with spaces")
		}
		stmt = s
	case "GET":
		var s Get
		s.Key, err = p.text("a key after GET")
		stmt = s
	case "DEL", "DELETE":
		var s Del
		s.Key, err = p.text("a key after " + cmd)
		stmt = s
	case "KEYS", "SCAN":
		var s Keys
		s.Values = cmd == "SCAN"
		s.Range, err = p.rangeClauses(true)
		stmt = s
	case "COUNT":
		var s Count
		s.Range, err = p.rangeClauses(false)
		stmt = s
	case "BEGIN":
		stmt = Begin{}
	case "COMMIT":
		stmt = Commit{}
	case "ROLLBACK":
		stmt = Rollback{}
	case "STATS":
		stmt = Stats{}
	case "HELP":
		stmt = Help{}
	case "EXIT", "QUIT":
		stmt = Exit{}
	default:
		return nil, errorAt(first, "unknown command %q; type HELP", first.Text)
	}
	if err != nil {
		return nil, err
	}
	if end := p.next(); end.Kind != Semi && end.Kind != End {
		return nil, errorAt(end, "unexpected %s after %s; use quotes for text with spaces, or ; between statements", describe(end), cmd)
	}
	return stmt, nil
}

// text := word | string
func (p *parser) text(what string) (string, error) {
	tok := p.peek()
	if tok.Kind != Word && tok.Kind != String {
		return "", errorAt(tok, "expected %s, found %s", what, describe(tok))
	}
	p.next()
	return tok.Text, nil
}

// rangeClauses := { FROM text | TO text | LIMIT number }, each at most once
func (p *parser) rangeClauses(limit bool) (Range, error) {
	var r Range
	seen := map[string]bool{}
	for p.peek().Kind == Word {
		tok := p.peek()
		clause := strings.ToUpper(tok.Text)
		if clause != "FROM" && clause != "TO" && (clause != "LIMIT" || !limit) {
			break // the statement() check reports it
		}
		if seen[clause] {
			return r, errorAt(tok, "%s is given twice", clause)
		}
		seen[clause] = true
		p.next()
		var err error
		switch clause {
		case "FROM":
			r.From, err = p.text("a key after FROM")
		case "TO":
			r.To, err = p.text("a key after TO")
		case "LIMIT":
			n := p.peek()
			if r.Limit, err = strconv.Atoi(n.Text); err != nil || n.Kind != Word || r.Limit < 1 {
				return r, errorAt(n, "expected a whole number above 0 after LIMIT, found %s", describe(n))
			}
			p.next()
		}
		if err != nil {
			return r, err
		}
	}
	return r, nil
}
