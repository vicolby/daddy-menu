// Package wireserver is the core's end of the wire.
// It gives the rest of the core messages in, messages out, and a done signal when the shell is gone.
package wireserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"github.com/vicolby/daddy-menu/core/hostcounters"
	"github.com/vicolby/daddy-menu/core/wire"
)

// Server is one handshaken connection to the shell.
type Server struct {
	conn     net.Conn
	version  wire.Version
	messages chan any
	done     chan struct{}
	closing  chan struct{}
	close    sync.Once
	sendMu   sync.Mutex
	err      error
}

// Serve accepts exactly one shell from ln and completes the handshake.
// It closes ln as soon as a shell arrives, so any later connection is refused.
// Canceling ctx abandons a shell that has not finished the handshake.
// A refused handshake returns a *wire.RefusedError after the shell has been sent the core's hello.
func Serve(ctx context.Context, ln net.Listener) (*Server, error) {
	stopAccept := context.AfterFunc(ctx, func() { ln.Close() })
	conn, err := ln.Accept()
	stopAccept()
	ln.Close()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("no shell connected: %w", ctx.Err())
		}
		return nil, fmt.Errorf("accept shell: %w", err)
	}

	stopHandshake := context.AfterFunc(ctx, func() { conn.Close() })
	version, err := handshake(conn)
	if !stopHandshake() {
		conn.Close()
		return nil, fmt.Errorf("shell did not finish the handshake: %w", ctx.Err())
	}
	if err != nil {
		conn.Close()
		return nil, err
	}

	s := &Server{
		conn:     conn,
		version:  version,
		messages: make(chan any),
		done:     make(chan struct{}),
		closing:  make(chan struct{}),
	}
	go s.read()
	return s, nil
}

// handshake reads the shell's hello and answers it even when refusing, so the shell can report both versions.
func handshake(conn net.Conn) (wire.Version, error) {
	msg, err := wire.Read(conn)
	if err != nil {
		return wire.Version{}, fmt.Errorf("read shell hello: %w", err)
	}
	peer, ok := msg.(wire.Hello)
	if !ok {
		return wire.Version{}, fmt.Errorf("first frame is %T: %w", msg, wire.ErrProtocol)
	}
	local := wire.Hello{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, Role: wire.RoleCore}
	if err := wire.Write(conn, local); err != nil {
		return wire.Version{}, fmt.Errorf("write core hello: %w", err)
	}
	return wire.Negotiate(local, peer)
}

func (s *Server) read() {
	defer close(s.done)
	defer close(s.messages)
	defer s.conn.Close()
	for {
		msg, err := wire.Read(s.conn)
		if err != nil {
			if !errors.Is(err, wire.ErrClosed) {
				s.err = err
			}
			return
		}
		hostcounters.WireMessage()
		select {
		case s.messages <- msg:
		case <-s.closing:
			return
		}
	}
}

// Version is the negotiated protocol version.
func (s *Server) Version() wire.Version { return s.version }

// Messages delivers each message from the shell and closes when the wire ends.
// A caller must drain it: the end of the wire is only seen between messages.
func (s *Server) Messages() <-chan any { return s.messages }

// Done is closed when the shell is gone.
func (s *Server) Done() <-chan struct{} { return s.done }

// Err is why the wire ended, once Done is closed or Messages has closed.
// It is nil when the socket closed, the normal way a shell goes away.
func (s *Server) Err() error { return s.err }

// Send writes one typed message to the shell. It is safe for concurrent use.
func (s *Server) Send(msg any) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	err := wire.Write(s.conn, msg)
	if err == nil {
		hostcounters.WireMessage()
	}
	return err
}

// Close ends the wire.
func (s *Server) Close() error {
	var err error
	s.close.Do(func() {
		close(s.closing)
		err = s.conn.Close()
	})
	return err
}
