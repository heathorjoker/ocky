// Package server lets many clients use one ocky database over TCP.
//
// The protocol is plain text. A client sends one line of the query language.
// The server answers with lines, each starting with a sign:
//
//	.text        one line of output
//	!12 text     a mistake at column 12 of the request
//	!text        any other error
//	$            the end of the answer
//	$*           the end of the answer; a transaction is open
//	$bye         the end of the answer; the server hangs up
package server

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/heathorjoker/ocky/query"
)

// MaxLine is the longest request or answer line, in bytes.
const MaxLine = 1 << 20

// ErrProtocol means the other side sent something that is not ocky's
// protocol.
var ErrProtocol = errors.New("not ocky's protocol")

// Answer is the server's answer to one request.
type Answer struct {
	Lines  []string // output, one entry per line
	ErrPos int      // column of a mistake in the request, counted from 0; -1 if none
	Err    string   // error message, "" if none
	InTx   bool     // a transaction is open after this request
	Bye    bool     // the server hangs up after this answer
}

// WriteAnswer writes an answer. A line break inside a value becomes a second
// output line, because the protocol is line by line.
func WriteAnswer(w *bufio.Writer, a Answer) error {
	for _, line := range a.Lines {
		for _, part := range strings.Split(line, "\n") {
			w.WriteString("." + strings.TrimSuffix(part, "\r") + "\n")
		}
	}
	if a.Err != "" {
		msg := strings.ReplaceAll(a.Err, "\n", " ")
		if a.ErrPos >= 0 {
			fmt.Fprintf(w, "!%d %s\n", a.ErrPos, msg)
		} else {
			fmt.Fprintf(w, "!%s\n", msg)
		}
	}
	switch {
	case a.Bye:
		w.WriteString("$bye\n")
	case a.InTx:
		w.WriteString("$*\n")
	default:
		w.WriteString("$\n")
	}
	return w.Flush()
}

// ReadAnswer reads lines up to and including the end line.
func ReadAnswer(r *bufio.Reader) (Answer, error) {
	a := Answer{ErrPos: -1}
	for {
		line, err := readLine(r)
		if err != nil {
			return a, err
		}
		if line == "" {
			return a, fmt.Errorf("%w: empty line", ErrProtocol)
		}
		sign, rest := line[0], line[1:]
		switch sign {
		case '.':
			a.Lines = append(a.Lines, rest)
		case '!':
			a.Err = rest
			if num, msg, ok := strings.Cut(rest, " "); ok {
				if pos, err := strconv.Atoi(num); err == nil && pos >= 0 {
					a.ErrPos, a.Err = pos, msg
				}
			}
		case '$':
			switch rest {
			case "":
			case "*":
				a.InTx = true
			case "bye":
				a.Bye = true
			default:
				return a, fmt.Errorf("%w: end line %q", ErrProtocol, line)
			}
			return a, nil
		default:
			return a, fmt.Errorf("%w: line starts with %q", ErrProtocol, sign)
		}
	}
}

// readLine reads one line without its line break. Over MaxLine bytes is an
// error, so that nobody can make the other side use unlimited memory.
func readLine(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		part, isPrefix, err := r.ReadLine()
		if err != nil {
			if err == io.EOF && b.Len() > 0 {
				err = io.ErrUnexpectedEOF
			}
			return "", err
		}
		if b.Len()+len(part) > MaxLine {
			return "", fmt.Errorf("%w: line longer than %d bytes", ErrProtocol, MaxLine)
		}
		b.Write(part)
		if !isPrefix {
			return b.String(), nil
		}
	}
}

// answerFor turns what a session gave back into an answer.
func answerFor(results []query.Result, err error, inTx bool) Answer {
	a := Answer{ErrPos: -1, InTx: inTx}
	for _, r := range results {
		if r.Kind == query.Quit {
			a.Bye = true
			break
		}
		a.Lines = append(a.Lines, r.Text()...)
	}
	var mistake *query.Error
	switch {
	case errors.As(err, &mistake):
		a.ErrPos, a.Err = mistake.Pos, mistake.Msg
	case err != nil:
		a.Err = err.Error()
	}
	return a
}
