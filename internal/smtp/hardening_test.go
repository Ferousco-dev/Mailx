package smtp

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/mail"
)

func TestSMTPServerRejectsAuthMidTransactionAndPostAuthAndCapsFailures(t *testing.T) {
	// 1. Mid-transaction AUTH and post-auth AUTH are rejected with 503.
	srv, cli := net.Pipe()
	defer cli.Close()
	cfg := DefaultConfig()
	cfg.RequireAuth = true
	cfg.Authenticator = func(_, pass string) (string, bool) {
		if pass == "good" {
			return "tenant-1", true
		}
		return "", false
	}
	done := make(chan error, 1)
	go func() { done <- HandleConnectionWithConfig(srv, cfg, nil) }()
	r := bufio.NewReader(cli)
	expect(t, r, "220")
	_, _ = cli.Write([]byte("EHLO client\r\n"))
	expectAuthEHLO(t, r)
	_, _ = cli.Write([]byte("AUTH PLAIN " + plain("u", "good") + "\r\n"))
	expect(t, r, "235")
	// Post-auth AUTH must be rejected (503).
	_, _ = cli.Write([]byte("AUTH PLAIN " + plain("u", "good") + "\r\n"))
	expect(t, r, "503")
	// Mid-transaction AUTH must be rejected (503).
	_, _ = cli.Write([]byte("MAIL FROM:<a@example.com>\r\n"))
	expect(t, r, "250")
	_, _ = cli.Write([]byte("AUTH PLAIN " + plain("u", "good") + "\r\n"))
	expect(t, r, "503")
	_, _ = cli.Write([]byte("QUIT\r\n"))
	expect(t, r, "221")
	<-done

	// 2. Repeated AUTH failures close the connection with 421 at MaxAuthFailures.
	srv2, cli2 := net.Pipe()
	defer cli2.Close()
	cfg2 := DefaultConfig()
	cfg2.RequireAuth = true
	cfg2.MaxAuthFailures = 3
	cfg2.Authenticator = func(_, _ string) (string, bool) { return "", false }
	done2 := make(chan error, 1)
	go func() { done2 <- HandleConnectionWithConfig(srv2, cfg2, nil) }()
	r2 := bufio.NewReader(cli2)
	expect(t, r2, "220")
	for range 3 {
		_, _ = cli2.Write([]byte("AUTH PLAIN " + plain("u", "wrong") + "\r\n"))
		expect(t, r2, "535")
	}
	expect(t, r2, "421")
	select {
	case <-done2:
	case <-time.After(time.Second):
		t.Fatal("server did not close connection after MaxAuthFailures")
	}
}

func TestSMTPServerHardAbortsOversizedDataDiscardAndCapsCommands(t *testing.T) {
	// 1. Oversized DATA exceeding MaxDiscardBytes aborts the connection immediately.
	srv, cli := net.Pipe()
	defer cli.Close()
	cfg := DefaultConfig()
	cfg.MaxMessageSize = 64
	cfg.MaxDiscardBytes = 128
	done := make(chan error, 1)
	go func() { done <- HandleConnectionWithConfig(srv, cfg, nil) }()
	r := bufio.NewReader(cli)
	expect(t, r, "220")
	_, _ = cli.Write([]byte("HELO client\r\n"))
	expect(t, r, "250")
	_, _ = cli.Write([]byte("MAIL FROM:<a@example.com>\r\n"))
	expect(t, r, "250")
	_, _ = cli.Write([]byte("RCPT TO:<b@example.com>\r\n"))
	expect(t, r, "250")
	_, _ = cli.Write([]byte("DATA\r\n"))
	expect(t, r, "354")
	// Stream 512 bytes with no .\r\n terminator — server must abort with 552 and close.
	go func() {
		_, _ = cli.Write([]byte(strings.Repeat("A", 512) + "\r\n"))
	}()
	expect(t, r, "552")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("server did not close connection after exceeding MaxDiscardBytes")
	}

	// 2. NOOP command flood closes at MaxCommands with 421.
	srv2, cli2 := net.Pipe()
	defer cli2.Close()
	cfg2 := DefaultConfig()
	cfg2.MaxCommands = 4
	done2 := make(chan error, 1)
	go func() { done2 <- HandleConnectionWithConfig(srv2, cfg2, nil) }()
	r2 := bufio.NewReader(cli2)
	expect(t, r2, "220")
	for range 4 {
		_, _ = cli2.Write([]byte("NOOP\r\n"))
		expect(t, r2, "250")
	}
	_, _ = cli2.Write([]byte("NOOP\r\n"))
	expect(t, r2, "421")
	select {
	case <-done2:
	case <-time.After(time.Second):
		t.Fatal("server did not close connection after MaxCommands")
	}

	// 3. Sink RejectError emits permanent 5xx instead of 451.
	srv3, cli3 := net.Pipe()
	defer cli3.Close()
	done3 := make(chan error, 1)
	go func() {
		done3 <- HandleConnectionWithConfig(srv3, DefaultConfig(), func(Session, mail.Message) error {
			return &RejectError{Code: 550, Enhanced: "5.7.1", Message: "Sender rejected"}
		})
	}()
	r3 := bufio.NewReader(cli3)
	expect(t, r3, "220")
	_, _ = cli3.Write([]byte("HELO client\r\n"))
	expect(t, r3, "250")
	_, _ = cli3.Write([]byte("MAIL FROM:<a@example.com>\r\n"))
	expect(t, r3, "250")
	_, _ = cli3.Write([]byte("RCPT TO:<b@example.com>\r\n"))
	expect(t, r3, "250")
	_, _ = cli3.Write([]byte("DATA\r\n"))
	expect(t, r3, "354")
	_, _ = cli3.Write([]byte("Subject: x\r\n\r\nbody\r\n.\r\n"))
	expect(t, r3, "550 5.7.1")
	_, _ = cli3.Write([]byte("QUIT\r\n"))
	expect(t, r3, "221")
	<-done3

	// 4. PreAuthTimeout closes idle unauthenticated sessions even when ReadTimeout is long.
	srv4, cli4 := net.Pipe()
	defer cli4.Close()
	cfg4 := DefaultConfig()
	cfg4.RequireAuth = true
	cfg4.ReadTimeout = 5 * time.Minute
	cfg4.PreAuthTimeout = 40 * time.Millisecond
	done4 := make(chan error, 1)
	go func() { done4 <- HandleConnectionWithConfig(srv4, cfg4, nil) }()
	r4 := bufio.NewReader(cli4)
	expect(t, r4, "220")
	select {
	case <-done4:
	case <-time.After(time.Second):
		t.Fatal("server did not close unauthenticated connection after PreAuthTimeout")
	}

	// 5. MaxErrors closes abusive syntax-error floods under DefaultConfig.
	srv5, cli5 := net.Pipe()
	defer cli5.Close()
	cfg5 := DefaultConfig()
	cfg5.MaxErrors = 3
	done5 := make(chan error, 1)
	go func() { done5 <- HandleConnectionWithConfig(srv5, cfg5, nil) }()
	r5 := bufio.NewReader(cli5)
	expect(t, r5, "220")
	for range 3 {
		_, _ = cli5.Write([]byte("BOGUS\r\n"))
		expect(t, r5, "500")
	}
	expect(t, r5, "421")
	select {
	case <-done5:
	case <-time.After(time.Second):
		t.Fatal("server did not close connection after MaxErrors")
	}
}
