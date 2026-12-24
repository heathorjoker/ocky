package server

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"sync"

	"github.com/heathorjoker/ocky/query"
	"github.com/heathorjoker/ocky/store"
)

// Server answers clients on a database. Each connection gets its own
// goroutine and its own session, so each client can have its own
// transaction.
type Server struct {
	db  *store.TreeStore
	Log *log.Logger // nil: no log

	mu       sync.Mutex
	conns    map[net.Conn]bool
	lns      []net.Listener
	stopping bool
	wg       sync.WaitGroup
}

// New returns a server for db.
func New(db *store.TreeStore) *Server {
	return &Server{db: db, conns: map[net.Conn]bool{}}
}

func (s *Server) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log.Printf(format, args...)
	}
}

// Serve accepts connections on ln until ln is closed or Shutdown is called.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		ln.Close()
		return nil
	}
	s.lns = append(s.lns, ln)
	s.mu.Unlock()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.mu.Lock()
		if s.stopping {
			s.mu.Unlock()
			conn.Close()
			continue
		}
		s.conns[conn] = true
		s.wg.Add(1)
		s.mu.Unlock()
		go s.handle(conn)
	}
}

// Shutdown stops the server cleanly:
//
//  1. no new connections are accepted,
//  2. every connection is closed, which rolls back its open transaction,
//  3. it waits until every client's goroutine has finished.
//
// A commit that is running finishes first; a client never gets an OK for a
// change that was not saved. Afterwards the database can be closed.
func (s *Server) Shutdown() {
	s.mu.Lock()
	s.stopping = true
	for _, ln := range s.lns {
		ln.Close()
	}
	for conn := range s.conns {
		conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// handle talks to one client: read a line, run it, answer, until the client
// leaves or says EXIT.
func (s *Server) handle(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		conn.Close()
	}()
	who := conn.RemoteAddr()
	s.logf("%s connected", who)

	sess := query.NewSession(s.db)
	defer func() {
		// A client that leaves in the middle of a transaction would
		// otherwise block every writer forever.
		if sess.Close() {
			s.logf("%s left with an open transaction: rolled back", who)
		}
		s.logf("%s disconnected", who)
	}()

	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	for {
		line, err := readLine(r)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logf("%s: %v", who, err)
			}
			return
		}
		results, err := sess.Run(line)
		answer := AnswerFor(results, err, sess.InTx())
		if err := WriteAnswer(w, answer); err != nil || answer.Bye {
			return
		}
	}
}
