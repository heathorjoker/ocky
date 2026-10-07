package store

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// Size limits. Lengths are stored in 4 bytes, so anything over 4 GB would
// silently wrap around; we refuse far earlier than that. On read, a length
// above these limits can only mean the file is damaged.
const (
	maxKeySize   = 64 << 10 // 64 KiB
	maxValueSize = 64 << 20 // 64 MiB
)

var (
	ErrKeyTooLarge   = errors.New("key too large")
	ErrValueTooLarge = errors.New("value too large")

	// ErrNotOckyFile means the file does not start with the ocky magic
	// bytes: it is some other kind of file, or one written before the
	// file header existed.
	ErrNotOckyFile = errors.New("not an ocky database file")

	// ErrUnsupportedVersion means the file is an ocky file, but in a
	// format version this build does not understand.
	ErrUnsupportedVersion = errors.New("unsupported file format version")

	// errTornRecord means the file ends in the middle of a record,
	// typically because the program crashed while writing it.
	errTornRecord = errors.New("torn record at end of log")

	// errCorrupt means a record header contains impossible values.
	errCorrupt = errors.New("corrupt record")

	// errUnknownOp means a record passed its CRC check but has an op we
	// do not know. The bytes are exactly as written, so this is not disk
	// damage: the file came from a newer or buggy version of ocky.
	errUnknownOp = errors.New("unknown op")

	// errChecksum means a record's bytes do not match its stored CRC:
	// something changed them after they were written.
	errChecksum = errors.New("checksum mismatch")
)

// crcTable selects the CRC32-C (Castagnoli) polynomial, which modern CPUs
// compute with a dedicated instruction.
var crcTable = crc32.MakeTable(crc32.Castagnoli)

// Every log file starts with an 8-byte header:
//
//	┌────────┬─────────┐
//	│ "OCKY" │ version │
//	│   4B   │   4B    │
//	└────────┴─────────┘
//
// The magic bytes identify the file as ours; the version says which
// record layout follows. Bump fileVersion whenever the layout changes.
const (
	fileMagic      = "OCKY"
	fileVersion    = 1 // 1: records carry a CRC32-C
	fileHeaderSize = 4 + 4
)

// encodeFileHeader returns the 8 bytes every log file starts with.
func encodeFileHeader() []byte {
	buf := make([]byte, fileHeaderSize)
	copy(buf[0:4], fileMagic)
	binary.BigEndian.PutUint32(buf[4:8], fileVersion)
	return buf
}

// checkFileHeader validates the first 8 bytes of a log file.
func checkFileHeader(hdr []byte) error {
	if string(hdr[0:4]) != fileMagic {
		return fmt.Errorf("%w: first bytes are %x, want %x (%q)", ErrNotOckyFile, hdr[0:4], fileMagic, fileMagic)
	}
	if v := binary.BigEndian.Uint32(hdr[4:8]); v != fileVersion {
		return fmt.Errorf("%w: file is version %d, this build reads version %d", ErrUnsupportedVersion, v, fileVersion)
	}
	return nil
}

// op says what a log record does.
type op byte

const (
	opSet    op = 1
	opDelete op = 2
)

// headerSize is the fixed part of every record:
// 4 bytes CRC + 1 byte op + 4 bytes key length + 4 bytes value length.
const headerSize = 4 + 1 + 4 + 4

// encodeRecord turns one change into bytes:
//
//	┌───────┬────┬─────────┬─────────┬─────┬───────┐
//	│ crc32 │ op │ key len │ val len │ key │ value │
//	│  4B   │ 1B │   4B    │   4B    │ N B │  M B  │
//	└───────┴────┴─────────┴─────────┴─────┴───────┘
//	        └──────── crc covers all of this ───────┘
//
// Numbers are big-endian (most significant byte first), so they read
// naturally in a hex dump: 5 is 00 00 00 05.
func encodeRecord(o op, key, value string) []byte {
	buf := make([]byte, headerSize+len(key)+len(value))
	buf[4] = byte(o)
	binary.BigEndian.PutUint32(buf[5:9], uint32(len(key)))
	binary.BigEndian.PutUint32(buf[9:13], uint32(len(value)))
	copy(buf[headerSize:], key)
	copy(buf[headerSize+len(key):], value)
	// Fill in the CRC last, once every byte it protects is in place.
	binary.BigEndian.PutUint32(buf[0:4], crc32.Checksum(buf[4:], crcTable))
	return buf
}

// appendLog is an append-only file of records.
type appendLog struct {
	f *os.File
}

// openLog opens the log at path, creating it if it does not exist.
// O_APPEND makes every write go to the end of the file.
//
// A new (empty) file gets the file header written first. An existing
// file is expected to have been checked by replay already.
func openLog(path string) (*appendLog, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Size() == 0 {
		if _, err := f.Write(encodeFileHeader()); err != nil {
			f.Close()
			return nil, err
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return nil, err
		}
	}
	return &appendLog{f: f}, nil
}

// checkSize rejects keys and values that are too big to store.
func checkSize(key, value string) error {
	if len(key) > maxKeySize {
		return ErrKeyTooLarge
	}
	if len(value) > maxValueSize {
		return ErrValueTooLarge
	}
	return nil
}

// append writes one record to the end of the log and forces it to disk.
func (l *appendLog) append(o op, key, value string) error {
	if err := checkSize(key, value); err != nil {
		return err
	}
	if _, err := l.f.Write(encodeRecord(o, key, value)); err != nil {
		return err
	}
	// Write only hands bytes to the OS, which may keep them in memory
	// for a while. Sync waits until they are physically on disk, so a
	// power cut right after this returns cannot lose the record.
	return l.f.Sync()
}

// close closes the log file.
func (l *appendLog) close() error {
	return l.f.Close()
}

// corruptionError describes the first bad record replay ran into.
// It carries the facts a caller needs to decide whether the damage can
// be repaired safely.
type corruptionError struct {
	offset   int64 // where the bad record starts
	end      int64 // where the bad record claims to end
	fileSize int64
	err      error // errTornRecord, errChecksum, errCorrupt or errUnknownOp
}

func (e *corruptionError) Error() string {
	return fmt.Sprintf("%v at byte %d", e.err, e.offset)
}

// Unwrap lets errors.Is see the cause, e.g. errors.Is(err, errChecksum).
func (e *corruptionError) Unwrap() error { return e.err }

// atTail reports whether the bad record reaches the end of the file,
// i.e. no data follows it. That is what a crash during the last write
// looks like; damage with data after it does not come from a crash.
func (e *corruptionError) atTail() bool { return e.end >= e.fileSize }

// decodeRecord reads exactly one record from r and verifies its CRC.
//
// size is the record's total length as declared by its header, so the
// caller knows where the next record starts. It is set even when the
// record turns out to be bad, as long as the header could be read.
//
// It returns io.EOF only when r is empty, i.e. the previous record
// ended exactly at the end of the file. Running out of bytes partway
// through a record returns errTornRecord; bytes that do not match the
// stored CRC return errChecksum.
func decodeRecord(r io.Reader) (o op, key, value string, size int64, err error) {
	// io.ReadFull keeps reading until the buffer is full. A plain Read
	// may legally return fewer bytes than asked for.
	var hdr [headerSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if err == io.ErrUnexpectedEOF {
			return 0, "", "", 0, errTornRecord // got some header bytes, not all
		}
		return 0, "", "", 0, err // io.EOF: clean end, or a real read error
	}

	storedCRC := binary.BigEndian.Uint32(hdr[0:4])
	keyLen := binary.BigEndian.Uint32(hdr[5:9])
	valLen := binary.BigEndian.Uint32(hdr[9:13])
	size = headerSize + int64(keyLen) + int64(valLen)

	// We cannot verify the CRC before reading the body, and we cannot read
	// the body without trusting the lengths. So check the lengths against
	// the limits first, purely so a damaged length cannot make us allocate
	// gigabytes. The CRC below then confirms they were really right.
	if keyLen > maxKeySize || valLen > maxValueSize {
		return 0, "", "", size, fmt.Errorf("%w: lengths %d/%d over limit", errCorrupt, keyLen, valLen)
	}

	body := make([]byte, keyLen+valLen)
	if _, err := io.ReadFull(r, body); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return 0, "", "", size, errTornRecord // header was there, body was cut off
		}
		return 0, "", "", size, err
	}

	// Recompute the CRC over op, lengths, key and value, exactly the bytes
	// encodeRecord covered, and compare with the stored one.
	crc := crc32.Update(0, crcTable, hdr[4:])
	crc = crc32.Update(crc, crcTable, body)
	if crc != storedCRC {
		return 0, "", "", size, fmt.Errorf("%w: stored %08x, computed %08x", errChecksum, storedCRC, crc)
	}

	// Only now is the header trustworthy.
	o = op(hdr[4])
	if o != opSet && o != opDelete {
		return 0, "", "", size, fmt.Errorf("%w %d", errUnknownOp, o)
	}
	return o, string(body[:keyLen]), string(body[keyLen:]), size, nil
}

// replay reads the log at path from start to end and rebuilds the
// key-value map it describes. A missing file means an empty database.
//
// goodEnd is the byte offset just past the last valid record: the file
// is trustworthy up to there. If replay hits a bad record, the error
// wraps a *corruptionError, and data still holds everything rebuilt up
// to goodEnd, so the caller can decide whether to keep it. replay itself
// never modifies the file.
func replay(path string) (data map[string]string, goodEnd int64, err error) {
	data = make(map[string]string)

	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return data, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	fileSize := info.Size()

	// bufio reads the file in 4 KB chunks, so each small ReadFull is
	// served from memory instead of costing a system call.
	r := bufio.NewReader(f)

	// An empty file is a database that was created but never written to
	// (the program may have stopped before writing the header).
	hdr := make([]byte, fileHeaderSize)
	if _, err := io.ReadFull(r, hdr); err != nil {
		if err == io.EOF {
			return data, 0, nil
		}
		if err == io.ErrUnexpectedEOF {
			ce := &corruptionError{offset: 0, end: fileSize, fileSize: fileSize, err: errTornRecord}
			return data, 0, fmt.Errorf("replay %s: file header: %w", path, ce)
		}
		return nil, 0, err
	}
	if err := checkFileHeader(hdr); err != nil {
		return nil, 0, fmt.Errorf("replay %s: %w", path, err)
	}

	offset := int64(fileHeaderSize) // where the current record starts
	for {
		o, key, value, size, err := decodeRecord(r)
		if err == io.EOF {
			return data, offset, nil
		}
		if err != nil {
			ce := &corruptionError{offset: offset, end: offset + size, fileSize: fileSize, err: err}
			if errors.Is(err, errTornRecord) {
				ce.end = fileSize // a torn record by definition runs into the end
			}
			return data, offset, fmt.Errorf("replay %s: %w", path, ce)
		}

		switch o {
		case opSet:
			data[key] = value
		case opDelete:
			delete(data, key)
		}
		offset += size
	}
}

// truncateFile cuts the file at path down to size bytes and makes sure
// the new length is on disk before returning.
func truncateFile(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return err
	}
	return f.Sync()
}
