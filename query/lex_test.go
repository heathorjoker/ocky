package query

import (
	"errors"
	"fmt"
	"testing"
)

func TestLex(t *testing.T) {
	for _, c := range []struct {
		text string
		want string
	}{
		{"", "[end@0]"},
		{"get alice", "[word:get@0 word:alice@4 end@9]"},
		{"  SET  a 1 ", "[word:SET@2 word:a@7 word:1@9 end@11]"},
		{"set 'my key' \"hello world\"", "[word:set@0 string:my key@4 string:hello world@13 end@26]"},
		{"set a 'it''s'", "[word:set@0 word:a@4 string:it's@6 end@13]"},
		{`set a "say ""hi"""`, `[word:set@0 word:a@4 string:say "hi"@6 end@18]`},
		{"set a ''", "[word:set@0 word:a@4 string:@6 end@8]"},
		{"begin;set a 1 ; commit", "[word:begin@0 ;@5 word:set@6 word:a@10 word:1@12 ;@14 word:commit@16 end@22]"},
		{"get a-b.c:d/e", "[word:get@0 word:a-b.c:d/e@4 end@13]"},
		{"get x'y'", "[word:get@0 word:x@4 string:y@5 end@8]"},
		{"set a 'line\nbreak'", "[word:set@0 word:a@4 string:line\nbreak@6 end@18]"},
		{"get héllo", "[word:get@0 word:héllo@4 end@10]"},
	} {
		tokens, err := Lex(c.text)
		if err != nil {
			t.Errorf("Lex(%q): %v", c.text, err)
			continue
		}
		if got := show(tokens); got != c.want {
			t.Errorf("Lex(%q)\n got %s\nwant %s", c.text, got, c.want)
		}
	}
}

func show(tokens []Token) string {
	var parts []string
	for _, tok := range tokens {
		switch tok.Kind {
		case Word:
			parts = append(parts, fmt.Sprintf("word:%s@%d", tok.Text, tok.Pos))
		case String:
			parts = append(parts, fmt.Sprintf("string:%s@%d", tok.Text, tok.Pos))
		case Semi:
			parts = append(parts, fmt.Sprintf(";@%d", tok.Pos))
		case End:
			parts = append(parts, fmt.Sprintf("end@%d", tok.Pos))
		}
	}
	return fmt.Sprint(parts)
}

func TestLexUnclosed(t *testing.T) {
	for text, pos := range map[string]int{
		"set a 'oops":  6,
		`set "a`:       4,
		"set a 'it''s": 6,
		"get 'a' 'b''": 8,
	} {
		_, err := Lex(text)
		var e *Error
		if !errors.As(err, &e) || e.Pos != pos {
			t.Errorf("Lex(%q): error %v, want one at %d", text, err, pos)
		}
	}
}
