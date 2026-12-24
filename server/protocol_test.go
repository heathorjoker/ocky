package server

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestAnswerRoundTrip(t *testing.T) {
	for _, a := range []Answer{
		{ErrPos: -1},
		{Lines: []string{"OK", "alice"}, ErrPos: -1},
		{Lines: []string{"OK"}, ErrPos: 12, Err: `unexpected "world" after SET`, InTx: true},
		{Lines: []string{""}, ErrPos: -1, Err: "no transaction is open"},
		{Lines: []string{". starts with a dot", "$ and a dollar", "! and a bang"}, ErrPos: -1},
		{ErrPos: -1, Bye: true},
	} {
		var buf bytes.Buffer
		w := bufio.NewWriter(&buf)
		if err := WriteAnswer(w, a); err != nil {
			t.Fatal(err)
		}
		got, err := ReadAnswer(bufio.NewReader(&buf))
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", a) {
			t.Errorf("sent %#v\n got %#v", a, got)
		}
	}
}

func TestAnswerWire(t *testing.T) {
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	WriteAnswer(w, Answer{Lines: []string{"OK", "two\nlines"}, ErrPos: 4, Err: "oops", InTx: true})
	want := ".OK\n.two\n.lines\n!4 oops\n$*\n"
	if buf.String() != want {
		t.Fatalf("wire = %q, want %q", buf.String(), want)
	}
}

func TestReadAnswerBad(t *testing.T) {
	for _, wire := range []string{
		"hello\n$\n",
		".OK\n$what\n",
		"\n",
		strings.Repeat("x", MaxLine+10) + "\n",
	} {
		if _, err := ReadAnswer(bufio.NewReader(strings.NewReader(wire))); !errors.Is(err, ErrProtocol) {
			t.Errorf("%.20q: error %v, want ErrProtocol", wire, err)
		}
	}
	// The connection ends in the middle of an answer.
	if _, err := ReadAnswer(bufio.NewReader(strings.NewReader(".OK\n.hal"))); err == nil {
		t.Error("a cut-off answer was accepted")
	}
}
