package delivery

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/dns"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/smtp"
	"github.com/Ferousco-dev/mailx/internal/transfer"
)

type ssrfResolver struct {
	records map[string][]dns.MX
}

func (r *ssrfResolver) LookupMX(_ context.Context, domain string) ([]dns.MX, error) {
	return r.records[domain], nil
}

type ssrfTransferResp struct {
	res transfer.Result
	err error
}

type ssrfTransfer struct {
	byDest map[string]ssrfTransferResp
}

func (f *ssrfTransfer) Transfer(_ context.Context, req transfer.Request) (transfer.Result, error) {
	resp := f.byDest[req.Destination]
	return resp.res, resp.err
}

func TestDeliveryEngineBlocksPrivateMXPermanentlyWithZeroConnections(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			_ = c.Close()
		}
	}()
	defer func() {
		_ = ln.Close()
		<-done
	}()

	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)

	// Default smtp.Client has AllowPrivate=false.
	client, err := smtp.NewClient(smtp.ClientConfig{
		Identity:    "mailx.example.com",
		DialTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := transfer.NewService(client)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &ssrfResolver{
		records: map[string][]dns.MX{
			"evil.example": {{Host: host, Preference: 10}},
		},
	}
	engine, err := NewEngine(resolver, svc, Config{SMTPPort: port, Shuffle: func([]dns.MX) {}})
	if err != nil {
		t.Fatal(err)
	}

	res, err := engine.Deliver(context.Background(), Request{
		Domain: "evil.example",
		Envelope: mail.Envelope{
			MailFrom:   "<sender@example.com>",
			Recipients: []string{"<victim@evil.example>"},
		},
		Raw: "From: <sender@example.com>\r\nTo: <victim@evil.example>\r\nSubject: test\r\n\r\nhi\r\n",
	})
	if err == nil {
		t.Fatal("expected delivery to private MX to fail")
	}
	if res.Accepted {
		t.Fatal("expected Accepted=false")
	}
	if res.Kind != KindTransferPermanent {
		t.Fatalf("res.Kind = %q, want %q", res.Kind, KindTransferPermanent)
	}
	if !errors.Is(err, smtp.ErrDestinationBlocked) {
		t.Fatalf("err = %v, want ErrDestinationBlocked", err)
	}
	if conns.Load() != 0 {
		t.Fatalf("listener received %d connections, want 0", conns.Load())
	}
}

func TestDeliveryEngineFallsBackPastBlockedMXToHealthyMX(t *testing.T) {
	resolver := &ssrfResolver{
		records: map[string][]dns.MX{
			"mixed.example": {
				{Host: "internal.mixed.example", Preference: 10},
				{Host: "public.mixed.example", Preference: 20},
			},
		},
	}
	tr := &ssrfTransfer{
		byDest: map[string]ssrfTransferResp{
			"internal.mixed.example:25": {
				res: transfer.Result{Destination: "internal.mixed.example:25", FailureStage: smtp.StageDial},
				err: &transfer.TransferError{
					Destination: "internal.mixed.example:25",
					Stage:       smtp.StageDial,
					Err:         &smtp.DeliveryError{Stage: smtp.StageDial, Err: smtp.ErrDestinationBlocked},
				},
			},
			"public.mixed.example:25": {
				res: transfer.Result{Destination: "public.mixed.example:25", Accepted: true, FinalCode: 250},
			},
		},
	}
	engine, err := NewEngine(resolver, tr, Config{SMTPPort: 25, Shuffle: func([]dns.MX) {}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine.Deliver(context.Background(), Request{
		Domain: "mixed.example",
		Envelope: mail.Envelope{
			MailFrom:   "<sender@example.com>",
			Recipients: []string{"<user@mixed.example>"},
		},
		Raw: "Subject: hi\r\n\r\nbody\r\n",
	})
	if err != nil || !res.Accepted {
		t.Fatalf("Deliver() = (%+v, %v), want Accepted=true", res, err)
	}
	if len(res.Attempts) != 2 {
		t.Fatalf("Attempts = %d, want 2 (blocked MX then public MX)", len(res.Attempts))
	}
}
