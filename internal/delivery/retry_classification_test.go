package delivery

import (
	"bufio"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/dns"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/smtp"
	"github.com/Ferousco-dev/mailx/internal/transfer"
)

type fixedMXResolver struct {
	host string
}

func (r fixedMXResolver) LookupMX(_ context.Context, _ string) ([]dns.MX, error) {
	return []dns.MX{{Host: r.host, Preference: 10}}, nil
}

// startDropServer accepts one SMTP connection, progresses up to dropAfter
// ("rcpt", "data", or "body"), then abruptly closes the TCP connection to
// simulate a mid-transaction EOF/ECONNRESET from a remote MTA.
func startDropServer(t *testing.T, dropAfter string) (string, int) {
	t.Helper()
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
				_, _ = c.Write([]byte("220 drop.test ESMTP\r\n"))
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					upper := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(upper, "EHLO"):
						_, _ = c.Write([]byte("250 drop.test\r\n"))
					case strings.HasPrefix(upper, "MAIL FROM"):
						_, _ = c.Write([]byte("250 2.1.0 OK\r\n"))
					case strings.HasPrefix(upper, "RCPT TO"):
						if dropAfter == "rcpt" {
							return
						}
						_, _ = c.Write([]byte("250 2.1.5 OK\r\n"))
					case upper == "DATA":
						if dropAfter == "data" {
							return
						}
						_, _ = c.Write([]byte("354 Go ahead\r\n"))
						for {
							dl, derr := r.ReadString('\n')
							if derr != nil || strings.TrimRight(dl, "\r\n") == "." {
								break
							}
						}
						if dropAfter == "body" {
							return
						}
						_, _ = c.Write([]byte("250 2.0.0 OK\r\n"))
					case upper == "QUIT":
						_, _ = c.Write([]byte("221 Bye\r\n"))
						return
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close(); <-done })
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)
	return host, port
}

// TestMidTransactionNetworkDropIsTemporary proves C6: abrupt TCP drops during
// RCPT TO, DATA, or waiting for the final DATA reply classify as
// KindTransferTemporary (retryable), never KindTransferPermanent.
func TestMidTransactionNetworkDropIsTemporary(t *testing.T) {
	for _, stage := range []string{"rcpt", "data", "body"} {
		t.Run("drop_at_"+stage, func(t *testing.T) {
			host, port := startDropServer(t, stage)
			client, err := smtp.NewClient(smtp.ClientConfig{
				Identity:     "mailx.local",
				AllowPrivate: true, // the drop server listens on loopback
				DialTimeout:  time.Second,
				ReadTimeout:  time.Second,
				WriteTimeout: time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			svc, err := transfer.NewService(client)
			if err != nil {
				t.Fatal(err)
			}
			engine, err := NewEngine(fixedMXResolver{host: host}, svc, Config{SMTPPort: port, Shuffle: func([]dns.MX) {}})
			if err != nil {
				t.Fatal(err)
			}
			res, err := engine.Deliver(context.Background(), Request{
				Domain: "drop.test",
				Envelope: mail.Envelope{
					MailFrom:   "<sender@example.com>",
					Recipients: []string{"<user@drop.test>"},
				},
				Raw: "From: <sender@example.com>\r\nTo: <user@drop.test>\r\nSubject: hi\r\n\r\nbody\r\n",
			})
			if err == nil {
				t.Fatal("expected error on dropped connection")
			}
			if res.Accepted {
				t.Fatal("expected Accepted=false")
			}
			if res.Kind != KindTransferTemporary {
				t.Fatalf("stage %s: res.Kind = %q, want %q (mid-transaction EOF must retry)", stage, res.Kind, KindTransferTemporary)
			}
			if !IsTemporary(err) {
				t.Fatalf("stage %s: IsTemporary(err) = false, want true (err=%v)", stage, err)
			}
		})
	}
}
