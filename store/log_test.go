package store

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncodeRecord(t *testing.T) {
	got := encodeRecord(opSet, "name", "alice")
	want := []byte{
		0x39, 0x25, 0x30, 0x80, // CRC32-C of everything below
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

	var want []byte
	want = append(want, encodeFileHeader()...)
	want = append(want, encodeRecord(opSet, "name", "alice")...)
	want = append(want, encodeRecord(opSet, "city", "paris")...)
	want = append(want, encodeRecord(opDelete, "city", "")...)
	if !bytes.Equal(data, want) {
		t.Fatalf("file contents do not match the header plus three appended records")
	}
}

// writeLog appends the given records to a fresh log file and returns its path.
func writeLog(t *testing.T, records ...[3]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ocky.db")
	l, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	for _, r := range records {
		o := opSet
		if r[0] == "del" {
			o = opDelete
		}
		if err := l.append(o, r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestReplay(t *testing.T) {
	path := writeLog(t,
		[3]string{"set", "name", "alice"},
		[3]string{"set", "city", "paris"},
		[3]string{"set", "name", "bob"}, // overwrite
		[3]string{"del", "city", ""},    // delete
		[3]string{"set", "note", "hello\nworld with spaces"},
	)

	data, _, err := replay(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"name": "bob", "note": "hello\nworld with spaces"}
	if len(data) != len(want) {
		t.Fatalf("replay = %v, want %v", data, want)
	}
	for k, v := range want {
		if data[k] != v {
			t.Fatalf("replay[%q] = %q, want %q", k, data[k], v)
		}
	}
}

func TestReplayMissingFile(t *testing.T) {
	data, _, err := replay(filepath.Join(t.TempDir(), "does-not-exist.db"))
	if err != nil {
		t.Fatalf("missing file: unexpected error %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("missing file: got %v, want empty map", data)
	}
}

// TestReplayTorn simulates a crash mid-write by chopping bytes off the
// end of the file, both inside the header and inside the body.
func TestReplayTorn(t *testing.T) {
	for _, chop := range []int{1, 5, 14} { // 1,5 cut the body; 14 cuts into the header
		path := writeLog(t,
			[3]string{"set", "name", "alice"},
			[3]string{"set", "city", "paris"},
		)
		info, _ := os.Stat(path)
		os.Truncate(path, info.Size()-int64(chop))

		data, _, err := replay(path)
		if !errors.Is(err, errTornRecord) {
			t.Fatalf("chop %d: err = %v, want errTornRecord", chop, err)
		}
		// Everything before the torn record must still be there.
		if data["name"] != "alice" || len(data) != 1 {
			t.Fatalf("chop %d: data = %v, want only name=alice", chop, data)
		}
	}
}

// TestReplayUnknownOp writes a record whose op is invalid but whose CRC
// is correct, as a buggy or newer version of ocky might.
func TestReplayUnknownOp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ocky.db")
	rec := encodeRecord(opSet, "k", "v")
	rec[4] = 7 // no such op
	binary.BigEndian.PutUint32(rec[0:4], crc32.Checksum(rec[4:], crcTable))
	os.WriteFile(path, withHeader(rec), 0o644)

	if _, _, err := replay(path); !errors.Is(err, errUnknownOp) {
		t.Fatalf("err = %v, want errUnknownOp", err)
	}
}

// TestReplayHugeLength checks that a damaged length field is rejected
// instead of making us allocate gigabytes of memory.
func TestReplayHugeLength(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ocky.db")
	rec := encodeRecord(opSet, "k", "v")
	binary.BigEndian.PutUint32(rec[9:13], 0xFFFFFFFF) // value length = 4 GB
	os.WriteFile(path, withHeader(rec), 0o644)

	if _, _, err := replay(path); !errors.Is(err, errCorrupt) {
		t.Fatalf("err = %v, want errCorrupt", err)
	}
}

func TestAppendTooLarge(t *testing.T) {
	l, err := openLog(filepath.Join(t.TempDir(), "ocky.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()

	bigKey := strings.Repeat("k", maxKeySize+1)
	if err := l.append(opSet, bigKey, "v"); !errors.Is(err, ErrKeyTooLarge) {
		t.Fatalf("big key: err = %v, want ErrKeyTooLarge", err)
	}
	bigValue := strings.Repeat("v", maxValueSize+1)
	if err := l.append(opSet, "k", bigValue); !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("big value: err = %v, want ErrValueTooLarge", err)
	}
}

// TestReplayChecksum flips one byte in each part of a record and checks
// that the CRC catches it. This is the "change a to A" experiment.
func TestReplayChecksum(t *testing.T) {
	// set name alice: crc 0-3, op 4, key len 5-8, val len 9-12,
	// key "name" 13-16, value "alice" 17-21.
	cases := []struct {
		name string
		pos  int
		b    byte
	}{
		{"crc", 0, 0x00},
		{"op", 4, 0x02},      // set -> delete
		{"key len", 8, 0x03}, // 4 -> 3
		{"key", 13, 'N'},     // name -> Name
		{"value", 17, 'A'},   // alice -> Alice
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "ocky.db")
		rec := encodeRecord(opSet, "name", "alice")
		rec[c.pos] = c.b
		os.WriteFile(path, withHeader(rec), 0o644)

		if _, _, err := replay(path); !errors.Is(err, errChecksum) {
			t.Errorf("%s changed: err = %v, want errChecksum", c.name, err)
		}
	}
}

// withHeader prefixes raw record bytes with a valid file header, for
// tests that build log files by hand.
func withHeader(records []byte) []byte {
	return append(encodeFileHeader(), records...)
}

func TestFileHeaderWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ocky.db")
	l, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	l.close()

	data, _ := os.ReadFile(path)
	want := []byte{'O', 'C', 'K', 'Y', 0x00, 0x00, 0x00, 0x01}
	if !bytes.Equal(data, want) {
		t.Fatalf("new file = %x, want %x", data, want)
	}

	// Reopening an existing file must not write a second header.
	l, _ = openLog(path)
	l.close()
	data, _ = os.ReadFile(path)
	if len(data) != fileHeaderSize {
		t.Fatalf("after reopen file is %d bytes, want %d", len(data), fileHeaderSize)
	}
}

func TestReplayFileHeader(t *testing.T) {
	cases := []struct {
		name    string
		content []byte
		wantErr error // nil means: opens fine as an empty database
	}{
		{"empty file", nil, nil},
		{"header only", encodeFileHeader(), nil},
		{"partial header", []byte("OCK"), errTornRecord},
		{"wrong magic", []byte("PK\x03\x04\x00\x00\x00\x01"), ErrNotOckyFile},
		{"brick 2 file", encodeRecord(opSet, "k", "v")[4:], ErrNotOckyFile}, // old layout: no header, no CRC
		{"future version", []byte{'O', 'C', 'K', 'Y', 0, 0, 0, 2}, ErrUnsupportedVersion},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "ocky.db")
		os.WriteFile(path, c.content, 0o644)

		data, _, err := replay(path)
		if c.wantErr == nil {
			if err != nil || len(data) != 0 {
				t.Errorf("%s: got %v, %v; want empty map, no error", c.name, data, err)
			}
			continue
		}
		if !errors.Is(err, c.wantErr) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.wantErr)
		}
	}
}
