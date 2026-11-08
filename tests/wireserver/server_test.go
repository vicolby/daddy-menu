package wireserver_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/core/wireserver"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

type result struct {
	srv *wireserver.Server
	err error
}

// listen binds a socket the way the core binary does and returns its path.
func listen(t *testing.T) (string, *net.UnixListener) {
	t.Helper()
	// t.TempDir paths can pass the 104-byte socket path limit.
	dir, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	t.Cleanup(func() { ln.Close() })
	return path, ln
}

func serve(ctx context.Context, ln net.Listener) <-chan result {
	ch := make(chan result, 1)
	go func() {
		srv, err := wireserver.Serve(ctx, ln)
		ch <- result{srv, err}
	}()
	return ch
}

func dial(t *testing.T, path string) *wireclient.Client {
	t.Helper()
	c, err := wireclient.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// connected returns a server and client that have finished the handshake.
func connected(t *testing.T) (*wireserver.Server, *wireclient.Client, string) {
	t.Helper()
	path, ln := listen(t)
	results := serve(context.Background(), ln)
	client := dial(t, path)
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	r := <-results
	if r.err != nil {
		t.Fatal(r.err)
	}
	t.Cleanup(func() { r.srv.Close() })
	return r.srv, client, path
}

func TestHandshakeNegotiatesVersion(t *testing.T) {
	path, ln := listen(t)
	results := serve(context.Background(), ln)
	client := dial(t, path)
	hello := wireclient.Current()
	hello.ProtocolMinor = wire.ProtocolMinor + 7
	got, err := client.Handshake(hello)
	if err != nil {
		t.Fatal(err)
	}
	want := wire.Version{Major: wire.ProtocolMajor, Minor: wire.ProtocolMinor}
	if got != want {
		t.Fatalf("client negotiated %v", got)
	}
	r := <-results
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.srv.Close()
	if r.srv.Version() != want {
		t.Fatalf("core negotiated %v", r.srv.Version())
	}
}

func TestMajorMismatchIsRefusedOnBothSides(t *testing.T) {
	path, ln := listen(t)
	results := serve(context.Background(), ln)
	client := dial(t, path)
	hello := wireclient.Current()
	hello.ProtocolMajor = wire.ProtocolMajor + 1
	_, clientErr := client.Handshake(hello)
	var refused *wire.RefusedError
	if !errors.As(clientErr, &refused) {
		t.Fatalf("client err %v", clientErr)
	}
	if want := "protocol mismatch: shell speaks 2.0, core speaks 1.0"; clientErr.Error() != want {
		t.Fatalf("client err %q", clientErr)
	}
	r := <-results
	if !errors.As(r.err, &refused) {
		t.Fatalf("core err %v", r.err)
	}
	if want := "protocol mismatch: core speaks 1.0, shell speaks 2.0"; r.err.Error() != want {
		t.Fatalf("core err %q", r.err)
	}
	if r.srv != nil {
		t.Fatal("refused handshake returned a server")
	}
	if _, err := client.Receive(); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("after refusal %v", err)
	}
}

func TestWrongRoleIsRefused(t *testing.T) {
	path, ln := listen(t)
	results := serve(context.Background(), ln)
	client := dial(t, path)
	hello := wireclient.Current()
	hello.Role = wire.RoleCore
	if err := client.Send(hello); err != nil {
		t.Fatal(err)
	}
	r := <-results
	var refused *wire.RefusedError
	if !errors.As(r.err, &refused) {
		t.Fatalf("core err %v", r.err)
	}
}

func TestFirstFrameMustBeHello(t *testing.T) {
	path, ln := listen(t)
	results := serve(context.Background(), ln)
	client := dial(t, path)
	// length 2, kind 999.
	if err := client.WriteRaw([]byte{2, 0, 0, 0, 0xe7, 0x03}); err != nil {
		t.Fatal(err)
	}
	r := <-results
	if !errors.Is(r.err, wire.ErrProtocol) {
		t.Fatalf("core err %v", r.err)
	}
	if _, err := client.Receive(); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("a bad first frame got a reply: %v", err)
	}
}

func TestClientCloseSignalsDone(t *testing.T) {
	srv, client, _ := connected(t)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	<-srv.Done()
	if _, open := <-srv.Messages(); open {
		t.Fatal("messages still open")
	}
	if err := srv.Err(); err != nil {
		t.Fatalf("a closed socket is a clean end, got %v", err)
	}
}

func TestMessagesInAndOut(t *testing.T) {
	srv, client, _ := connected(t)
	sent := wireclient.Current()
	if err := client.Send(sent); err != nil {
		t.Fatal(err)
	}
	if got := <-srv.Messages(); got != sent {
		t.Fatalf("in %+v", got)
	}
	out := wire.Hello{ProtocolMajor: 3, ProtocolMinor: 4, Role: wire.RoleCore}
	if err := srv.Send(out); err != nil {
		t.Fatal(err)
	}
	got, err := client.Receive()
	if err != nil {
		t.Fatal(err)
	}
	if got != out {
		t.Fatalf("out %+v", got)
	}
}

func TestSecondConnectionIsRefused(t *testing.T) {
	srv, _, path := connected(t)
	if _, err := wireclient.Dial(path); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("second dial %v", err)
	}
	select {
	case <-srv.Done():
		t.Fatal("second connection ended the first")
	default:
	}
}

func TestCancelBeforeConnect(t *testing.T) {
	_, ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	results := serve(ctx, ln)
	cancel()
	r := <-results
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("err %v", r.err)
	}
}

func TestCancelDuringHandshake(t *testing.T) {
	path, ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := serve(ctx, ln)
	client := dial(t, path)
	// A hello that stops halfway leaves the core waiting on the rest.
	if err := client.WriteRaw([]byte{7, 0}); err != nil {
		t.Fatal(err)
	}
	cancel()
	r := <-results
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("err %v", r.err)
	}
	if _, err := client.Receive(); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("after cancel %v", err)
	}
}

func TestProtocolErrorEndsTheWire(t *testing.T) {
	srv, client, _ := connected(t)
	// A length over the frame maximum.
	if err := client.WriteRaw([]byte{0xff, 0xff, 0xff, 0xff}); err != nil {
		t.Fatal(err)
	}
	<-srv.Done()
	if !errors.Is(srv.Err(), wire.ErrProtocol) {
		t.Fatalf("err %v", srv.Err())
	}
}

func TestSendAfterClientIsGone(t *testing.T) {
	srv, client, _ := connected(t)
	client.Close()
	<-srv.Done()
	if err := srv.Send(wireclient.Current()); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("err %v", err)
	}
}

func TestCloseReleasesAnUnreadMessage(t *testing.T) {
	srv, client, _ := connected(t)
	if err := client.Send(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	<-srv.Done()
	if err := srv.Err(); err != nil {
		t.Fatalf("err %v", err)
	}
}
