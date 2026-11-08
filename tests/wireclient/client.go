// Package wireclient is the wire test client: a headless Go program that speaks the shell side of the wire.
package wireclient

import (
	"fmt"
	"net"

	"github.com/vicolby/daddy-menu/core/wire"
)

// Client is one connection to a core.
type Client struct {
	conn net.Conn
}

// Current is the shell-role hello that speaks this host's protocol.
func Current() wire.Hello {
	return wire.Hello{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		Role:          wire.RoleShell,
	}
}

// Dial connects to the core listening on path.
func Dial(path string) (*Client, error) {
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn}, nil
}

// Handshake sends hello, reads the core's hello, and applies the shell's side of the negotiation.
// A refusal is a *wire.RefusedError.
func (c *Client) Handshake(hello wire.Hello) (wire.Version, error) {
	if err := wire.Write(c.conn, hello); err != nil {
		return wire.Version{}, fmt.Errorf("write hello: %w", err)
	}
	msg, err := wire.Read(c.conn)
	if err != nil {
		return wire.Version{}, fmt.Errorf("read hello: %w", err)
	}
	peer, ok := msg.(wire.Hello)
	if !ok {
		return wire.Version{}, fmt.Errorf("first frame is %T: %w", msg, wire.ErrProtocol)
	}
	return wire.Negotiate(hello, peer)
}

// Send writes one typed message.
func (c *Client) Send(msg any) error {
	return wire.Write(c.conn, msg)
}

// WriteRaw writes bytes that need not be a legal frame.
func (c *Client) WriteRaw(data []byte) error {
	_, err := c.conn.Write(data)
	return err
}

// Receive reads one typed message.
func (c *Client) Receive() (any, error) {
	return wire.Read(c.conn)
}

// Close closes the socket, which is how the client leaves the wire.
func (c *Client) Close() error {
	return c.conn.Close()
}
