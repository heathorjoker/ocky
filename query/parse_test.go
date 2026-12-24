package query

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for text, want := range map[string]string{
		"":                              "[]",
		"set alice oslo":                "[{alice oslo}]",
		"SET 'my key' 'hello world'":    "[{my key hello world}]",
		"Get set":                       "[{set}]",
		"del a; delete b":               "[{a} {b}]",
		"begin; set a 1;; commit;":      "[{} {a 1} {}]",
		"keys":                          "[{{  0} false}]",
		"keys from b to k limit 3":      "[{{b k 3} false}]",
		"SCAN LIMIT 2 TO k":             "[{{ k 2} true}]",
		"count from a":                  "[{{a  0}}]",
		"rollback;stats;help;exit;quit": "[{} {} {} {} {}]",
		"get from":                      "[{from}]",
		"set a ''":                      "[{a }]",
	} {
		stmts, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		if got := fmt.Sprint(stmts); got != want {
			t.Errorf("Parse(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestParseTypes(t *testing.T) {
	stmts, err := Parse("set a 1; get a; keys; scan; count; begin; commit; rollback")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, s := range stmts {
		kinds = append(kinds, fmt.Sprintf("%T", s))
	}
	want := "query.Set query.Get query.Keys query.Keys query.Count query.Begin query.Commit query.Rollback"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("got %s", got)
	}
}

// TestParseErrors checks the message and that it points at the right place.
func TestParseErrors(t *testing.T) {
	for _, c := range []struct {
		text string
		pos  int
		msg  string
	}{
		{"sett a 1", 0, `unknown command "sett"`},
		{"set", 3, "expected a key after SET, found end of input"},
		{"set a", 5, "expected a value after the key"},
		{"set a hello world", 12, `unexpected "world" after SET`},
		{"get a b", 6, `unexpected "b" after GET`},
		{"get ;", 4, "expected a key after GET, found ';'"},
		{"'set' a 1", 0, `expected a command, found the string "set"`},
		{"keys limit 0", 11, "expected a whole number above 0 after LIMIT"},
		{"keys limit x", 11, `found "x"`},
		{"keys from a from b", 12, "FROM is given twice"},
		{"count limit 3", 6, `unexpected "limit" after COUNT`},
		{"begin; set a", 12, "expected a value"},
		{"set a 'oops", 6, "is never closed"},
	} {
		_, err := Parse(c.text)
		var e *Error
		if !errors.As(err, &e) || e.Pos != c.pos || !strings.Contains(e.Msg, c.msg) {
			t.Errorf("Parse(%q): error %v; want %q at %d", c.text, err, c.msg, c.pos)
		}
	}
}
