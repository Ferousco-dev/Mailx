package smtp

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/mail"
)

// TestClientMultilineReplyTarpitBoundedBySingleDeadline proves H14: a tarpit
// server dripping continuation lines faster than ReadTimeout cannot stretch a
// single reply past one ReadTimeout.
func TestClientMultilineReplyTarpitBoundedBySingleDeadline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var linesSent atomic.Int32
	stopSrv := make(chan struct{})
	defer close(stopSrv)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		// Drip a continuation line every 35ms (faster than ReadTimeout=120ms),
		// up to 30 lines (~1.05s total). Old code reset ReadTimeout on every
		// line and waited the entire 1.05s; new code aborts around 120ms.
		for i := 0; i < 30; i++ {
			select {
			case <-stopSrv:
				return
			default:
			}
			if _, err := conn.Write([]byte("220-slow tarpit line\r\n")); err != nil {
				return
			}
			linesSent.Add(1)
			time.Sleep(35 * time.Millisecond)
		}
		_, _ = conn.Write([]byte("220 done\r\n"))
	}()

	cfg := DefaultClientConfig()
	cfg.AllowPrivate = true
	cfg.ReadTimeout = 120 * time.Millisecond
	cfg.WriteTimeout = 120 * time.Millisecond
	cfg.SessionTimeout = 5 * time.Second
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = client.Send(context.Background(), DeliveryRequest{
		Address:  ln.Addr().String(),
		Envelope: mail.Envelope{MailFrom: "<a@example.com>", Recipients: []string{"<b@example.com>"}},
		Raw:      "Subject: hi\r\n\r\nhello\r\n",
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected tarpit greeting to time out, got nil error")
	}
	if errors.Is(err, ErrDestinationBlocked) {
		t.Fatalf("unexpected SSRF block on loopback test server: %v", err)
	}
	if linesSent.Load() == 0 {
		t.Fatal("tarpit server never sent any continuation lines")
	}
	if elapsed > 450*time.Millisecond {
		t.Fatalf("tarpit reply took %v, want bounded near ReadTimeout (120ms)", elapsed)
	}
}

// TestClientCancelledContextNeverOverwritesSocketDeadline proves M8: once ctx
// is canceled, subsequent protocol steps (such as QUIT after DATA acceptance)
// fail immediately instead of resetting a long WriteTimeout/ReadTimeout.
func TestClientCancelledContextNeverOverwritesSocketDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	testDone := make(chan struct{})
	defer close(testDone)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		_, _ = conn.Write([]byte("220 ready\r\n"))
		_, _ = r.ReadString('\n') // EHLO
		_, _ = conn.Write([]byte("250 ok\r\n"))
		_, _ = r.ReadString('\n') // MAIL FROM
		_, _ = conn.Write([]byte("250 ok\r\n"))
		_, _ = r.ReadString('\n') // RCPT TO
		_, _ = conn.Write([]byte("250 ok\r\n"))
		_, _ = r.ReadString('\n') // DATA
		_, _ = conn.Write([]byte("354 go\r\n"))
		for {
			line, err := r.ReadString('\n')
			if err != nil || line == ".\r\n" {
				break
			}
		}
		_, _ = conn.Write([]byte("250 accepted\r\n"))
		// Wait until the client has observed 250 accepted and issued QUIT,
		// then cancel ctx and stall forever without sending 221.
		quitLine, err := r.ReadString('\n')
		if err == nil && strings.HasPrefix(strings.ToUpper(quitLine), "QUIT") {
			cancel()
		}
		<-testDone
	}()

	cfg := DefaultClientConfig()
	cfg.AllowPrivate = true
	cfg.ReadTimeout = 5 * time.Second
	cfg.WriteTimeout = 5 * time.Second
	cfg.SessionTimeout = 5 * time.Second
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := client.Send(ctx, DeliveryRequest{
		Address:  ln.Addr().String(),
		Envelope: mail.Envelope{MailFrom: "<a@example.com>", Recipients: []string{"<b@example.com>"}},
		Raw:      "Subject: hi\r\n\r\nhello\r\n",
	})
	elapsed := time.Since(start)
	if err != nil || !res.Accepted {
		t.Fatalf("expected accepted result, got res=%+v err=%v", res, err)
	}
	if res.QuitError == nil {
		t.Fatal("expected QuitError when context canceled during stalled QUIT")
	}
	if elapsed > time.Second {
		t.Fatalf("post-cancel QUIT stalled for %v, want immediate abort", elapsed)
	}
}

// TestClientSessionAlreadyCancelledFailsWriteAndReadImmediately directly pins M8:
// calling write() or readReply() after ctx is canceled never resets a socket
// deadline and returns context.Canceled immediately even when the peer stalls.
func TestClientSessionAlreadyCancelledFailsWriteAndReadImmediately(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cfg := DefaultClientConfig()
	cfg.ReadTimeout = 5 * time.Second
	cfg.WriteTimeout = 5 * time.Second
	s := &clientSession{
		config: cfg,
		raw:    c1,
		conn:   c1,
		reader: bufio.NewReader(c1),
		ctx:    ctx,
	}

	start := time.Now()
	if err := s.write("QUIT\r\n"); !errors.Is(err, context.Canceled) {
		t.Fatalf("write on canceled ctx = %v, want context.Canceled", err)
	}
	if _, _, _, err := s.readReply(); !errors.Is(err, context.Canceled) {
		t.Fatalf("readReply on canceled ctx = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("canceled write/readReply took %v, want immediate", elapsed)
	}
}
