package smtp

import (
	"context"
	"net"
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
			time.Sleep(35 * time.Millisecond)
		}
		_, _ = conn.Write([]byte("220 done\r\n"))
	}()

	cfg := DefaultClientConfig()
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

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		_, _ = conn.Write([]byte("220 ready\r\n"))
		_, _ = conn.Read(buf) // EHLO
		_, _ = conn.Write([]byte("250 ok\r\n"))
		_, _ = conn.Read(buf) // MAIL FROM
		_, _ = conn.Write([]byte("250 ok\r\n"))
		_, _ = conn.Read(buf) // RCPT TO
		_, _ = conn.Write([]byte("250 ok\r\n"))
		_, _ = conn.Read(buf) // DATA
		_, _ = conn.Write([]byte("354 go\r\n"))
		_, _ = conn.Read(buf) // message + .\r\n
		_, _ = conn.Write([]byte("250 accepted\r\n"))
		// Cancel ctx right as 250 is sent, then stall on QUIT forever.
		cancel()
		time.Sleep(5 * time.Second)
	}()

	cfg := DefaultClientConfig()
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
	if elapsed > time.Second {
		t.Fatalf("post-cancel QUIT stalled for %v, want immediate abort", elapsed)
	}
}
