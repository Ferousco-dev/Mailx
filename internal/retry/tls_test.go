package retry

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/dns"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/smtp"
	"github.com/Ferousco-dev/mailx/internal/transfer"
)

// A delivery that failed only because TLS could not be established surfaces as
// KindTransferTemporary, which the existing policy retries; there is no
// separate TLS retry system.
func TestTLSFailureKindIsRetriedByExistingPolicy(t *testing.T) {
	res := delivery.Result{Kind: delivery.KindTransferTemporary}
	err := &delivery.Error{Kind: delivery.KindTransferTemporary, Temporary: true}
	if Decide(res, err) != Retry {
		t.Fatal("temporary transfer failure (TLS) must be retried")
	}
	// Acceptance still wins over any later error, TLS or otherwise.
	res.Accepted = true
	if Decide(res, err) != TerminalSuccess {
		t.Fatal("Accepted=true must never be retried")
	}
}

type staticMXResolver struct {
	host string
}

func (r staticMXResolver) LookupMX(_ context.Context, _ string) ([]dns.MX, error) {
	return []dns.MX{{Host: r.host, Preference: 10}}, nil
}

// TestCoordinatorRetriesRealTLSHandshakeTimeout proves C5 end-to-end across
// smtp.Client -> transfer.Service -> delivery.Engine -> retry.Coordinator:
// a real TLS handshake timeout wraps context.DeadlineExceeded inside
// KindTransferTemporary and must schedule a retry, never TerminalFailure.
func TestCoordinatorRetriesRealTLSHandshakeTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				_, _ = c.Write([]byte("220 stall.test ESMTP\r\n"))
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					u := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(u, "EHLO"):
						_, _ = c.Write([]byte("250-stall.test\r\n250 STARTTLS\r\n"))
					case u == "STARTTLS":
						_, _ = c.Write([]byte("220 Ready\r\n"))
						// Stall silently during the TLS handshake until the client closes.
						buf := make([]byte, 512)
						for {
							if _, err := c.Read(buf); err != nil {
								return
							}
						}
					}
				}
			}(conn)
		}
	}()
	defer func() { _ = ln.Close(); <-done }()

	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)

	client, err := smtp.NewClient(smtp.ClientConfig{
		Identity:     "mailx.local",
		AllowPrivate: true, // the stalling server listens on loopback
		DialTimeout:  time.Second,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
		TLS:          smtp.TLSConfig{HandshakeTimeout: 60 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := transfer.NewService(client)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := delivery.NewEngine(staticMXResolver{host: host}, svc, delivery.Config{
		SMTPPort: port,
		Shuffle:  func([]dns.MX) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := NewCoordinator(engine, DefaultBackoffPolicy(), DefaultAttemptLimit())
	if err != nil {
		t.Fatal(err)
	}

	state := &State{}
	outcome, err := coord.Attempt(context.Background(), state, delivery.Request{
		Domain: "stall.test",
		Envelope: mail.Envelope{
			MailFrom:   "<sender@example.com>",
			Recipients: []string{"<user@stall.test>"},
		},
		Raw: "From: <sender@example.com>\r\nTo: <user@stall.test>\r\nSubject: hi\r\n\r\nbody\r\n",
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("Attempt error = %v", err)
	}
	if !errors.Is(outcome.DeliveryError, context.DeadlineExceeded) {
		t.Fatalf("expected underlying DeliveryError to wrap context.DeadlineExceeded, got %v", outcome.DeliveryError)
	}
	if outcome.Status != StatusRetryable || outcome.Schedule == nil {
		t.Fatalf("TLS handshake timeout must retry (StatusRetryable + schedule), got status=%v schedule=%+v", outcome.Status, outcome.Schedule)
	}
}
