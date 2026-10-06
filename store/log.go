package store

import (
	"encoding/binary"
	"os"
)

// op says what a log record does.
type op byte

const (
	opSet    op = 1
	opDelete op = 2
)

// headerSize is the fixed part of every record:
// 1 byte op + 4 bytes key length + 4 bytes value length.
const headerSize = 1 + 4 + 4

// encodeRecord turns one change into bytes:
//
//	┌────┬─────────┬─────────┬─────┬───────┐
//	│ op │ key len │ val len │ key │ value │
//	│ 1B │   4B    │   4B    │ N B │  M B  │
//	└────┴─────────┴─────────┴─────┴───────┘
//
// Lengths are big-endian (most significant byte first), so they read
// naturally in a hex dump: 5 is 00 00 00 05.
func encodeRecord(o op, key, value string) []byte {
	buf := make([]byte, headerSize+len(key)+len(value))
	buf[0] = byte(o)
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(key)))
	binary.BigEndian.PutUint32(buf[5:9], uint32(len(value)))
	copy(buf[headerSize:], key)
	copy(buf[headerSize+len(key):], value)
	return buf
}

// appendLog is an append-only file of records.
type appendLog struct {
	f *os.File
}

// openLog opens the log at path, creating it if it does not exist.
// O_APPEND makes every write go to the end of the file.
func openLog(path string) (*appendLog, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &appendLog{f: f}, nil
}

// append writes one record to the end of the log and forces it to disk.
func (l *appendLog) append(o op, key, value string) error {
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
