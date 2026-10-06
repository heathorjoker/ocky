package store

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestEncodeRecord(t *testing.T) {
	got := encodeRecord(opSet, "name", "alice")
	want := []byte{
		0x01,                   // op = set
		0x00, 0x00, 0x00, 0x04, // key len = 4
		0x00, 0x00, 0x00, 0x05, // val len = 5
		'n', 'a', 'm', 'e',
		'a', 'l', 'i', 'c', 'e',
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("encodeRecord =\n%x\nwant\n%x", got, want)
	}
}

func TestAppendLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ocky.db")

	l, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	l.append(opSet, "name", "alice")
	l.append(opSet, "city", "paris")
	l.append(opDelete, "city", "")
	l.close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("log file is %d bytes:\n%s", len(data), hex.Dump(data))

	want := append(encodeRecord(opSet, "name", "alice"),
		append(encodeRecord(opSet, "city", "paris"),
			encodeRecord(opDelete, "city", "")...)...)
	if !bytes.Equal(data, want) {
		t.Fatalf("file contents do not match the three appended records")
	}
}
