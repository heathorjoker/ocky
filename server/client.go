package server

import (
	"bufio"
	"fmt"
	"net"
	"strings"
)

// Client is a connection to an ocky server.
type Client struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
}

// Dial connects to the server at addr, such as "localhost:7070".
func Dial(addr string) (*Client, error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, r: bufio.NewReader(conn), w: bufio.NewWriter(conn)}, nil
}

// Ask sends one line of the query language and waits for the whole answer.
func (c *Client) Ask(line string) (Answer, error) {
	if strings.ContainsAny(line, "\r\n") {
		return Answer{}, fmt.Errorf("a request is one line; it may not contain a line break")
	}
	if _, err := c.w.WriteString(line + "\n"); err != nil {
		return Answer{}, err
	}
	if err := c.w.Flush(); err != nil {
		return Answer{}, err
	}
	return ReadAnswer(c.r)
}

// Close hangs up. The server rolls back a transaction that is still open.
func (c *Client) Close() error { return c.conn.Close() }
