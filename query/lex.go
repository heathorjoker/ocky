// Package query is ocky's query language: a lexer that cuts text into tokens,
// a parser that builds statements out of them, and an executor that runs the
// statements on a database.
package query

import (
	"fmt"
	"strings"
	"unicode"
)

// Kind says what sort of token it is.
type Kind int

const (
	Word   Kind = iota // a bare word: SET, alice, 42, a-b.c
	String             // text in quotes, without them: 'hello world'
	Semi               // ;
	End                // the end of the text
)

func (k Kind) String() string {
	return [...]string{"word", "string", "';'", "end of input"}[k]
}

// Token is one piece of the text.
type Token struct {
	Kind Kind
	Text string // a word as written, a string without its quotes
	Pos  int    // where it starts in the text, counted in bytes from 0
}

// Error is a mistake in the text, with the place it was found.
type Error struct {
	Pos int
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("at column %d: %s", e.Pos+1, e.Msg) }

// Lex cuts text into tokens. The last token is always End.
//
//   - Spaces separate tokens and are thrown away.
//   - ';' is a token of its own.
//   - A quote, ' or ", starts a string that runs to the same quote. Inside, a
//     doubled quote stands for one: 'it”s'. Line breaks are allowed.
//   - Anything else runs to the next space, quote or ';' and is a word.
//
// The lexer does not know about keywords: whether "set" is a command or a key
// depends on where it stands, and only the parser knows that.
func Lex(text string) ([]Token, error) {
	var tokens []Token
	i := 0
	for i < len(text) {
		c := rune(text[i])
		switch {
		case unicode.IsSpace(c):
			i++
		case c == ';':
			tokens = append(tokens, Token{Kind: Semi, Text: ";", Pos: i})
			i++
		case c == '\'' || c == '"':
			s, next, err := lexString(text, i)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, Token{Kind: String, Text: s, Pos: i})
			i = next
		default:
			start := i
			for i < len(text) && !strings.ContainsRune(" \t\r\n;'\"", rune(text[i])) {
				i++
			}
			tokens = append(tokens, Token{Kind: Word, Text: text[start:i], Pos: start})
		}
	}
	return append(tokens, Token{Kind: End, Pos: len(text)}), nil
}

// lexString reads the string starting with the quote at text[start]. It
// returns its contents and where the next token may start.
func lexString(text string, start int) (string, int, error) {
	quote := text[start]
	var b strings.Builder
	i := start + 1
	for {
		j := strings.IndexByte(text[i:], quote)
		if j < 0 {
			return "", 0, &Error{Pos: start, Msg: fmt.Sprintf("this %c is never closed", quote)}
		}
		b.WriteString(text[i : i+j])
		i += j + 1
		if i < len(text) && text[i] == quote { // doubled: one quote, go on
			b.WriteByte(quote)
			i++
			continue
		}
		return b.String(), i, nil
	}
}
