package interp

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestNetSendReturnsPartialWrite(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	client, err := net.DialTCP("tcp4", nil, ln.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	peer, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Close() }()
	if err := client.SetWriteBuffer(4096); err != nil {
		t.Fatal(err)
	}

	// Leave the peer unread. A write-all implementation would block
	// until the peer drained the socket or closed it.
	it := New(nil, "", io.Discard, io.Discard)
	fd := it.addSock(streamSock(client))
	data := make([]Value, 1<<20)
	var b Value = mkInt(tyU8, 1)
	for i := range data {
		data[i] = b
	}
	view := &Access{Seq: &seqRef{elems: func() []Value { return data }, hi: len(data)}}
	done := make(chan int64, 1)
	go func() {
		result := netSend(it, []Value{mkInt(tyI32, uint64(fd)), view}, callCtx{})
		done <- signedOf(result[0].(Int))
	}()
	select {
	case n := <-done:
		if n <= 0 || n >= int64(len(data)) {
			t.Fatalf("expected a partial write, got %d", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("send waited for the entire buffer")
	}
}
