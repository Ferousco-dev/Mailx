package smtp

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/mail"
)

func TestIsPublicIPBlocksAllNonPublicRanges(t *testing.T) {
	blocked := []string{
		"0.0.0.0",
		"0.1.2.3",
		"127.0.0.1",
		"127.255.255.254",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"192.0.0.1",
		"192.0.2.1",
		"198.18.0.1",
		"198.51.100.1",
		"203.0.113.1",
		"224.0.0.1",
		"240.0.0.1",
		"255.255.255.255",
		"::",
		"::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.1",
		"::127.0.0.1",
		"::ffff:0:127.0.0.1",
		"64:ff9b::169.254.169.254",
		"64:ff9b:1::10.0.0.1",
		"100::1",
		"2001::1",
		"2001:2::1",
		"2001:10::1",
		"2001:20::1",
		"2001:db8::1",
		"3fff::1",
		"2002:7f00:1::1",
		"fc00::1",
		"fd12:3456:789a::1",
		"fe80::1",
		"fec0::1",
		"ff02::1",
		// Zone IDs must never bypass prefix checks or reach local interfaces.
		"2001:db8::1%eth0",
		"2606:4700:4700::1111%eth0",
		"fe80::1%lo0",
	}
	for _, raw := range blocked {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if isPublicIP(ip) {
			t.Errorf("isPublicIP(%q) = true, want false", raw)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"2606:4700:4700::1111",
		"2001:4860:4860::8888",
		"::ffff:93.184.216.34",
	}
	for _, raw := range allowed {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if !isPublicIP(ip) {
			t.Errorf("isPublicIP(%q) = false, want true", raw)
		}
	}
}

func TestClientDefaultBlocksLoopbackWithZeroConnections(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = c.Close()
		}
	}()
	defer func() {
		_ = ln.Close()
		<-done
	}()

	_, port, _ := net.SplitHostPort(ln.Addr().String())
	// Default ClientConfig has AllowPrivate=false (fail-closed).
	client, err := NewClient(ClientConfig{
		Identity:    "mailx.example.com",
		DialTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	req := DeliveryRequest{
		Envelope: mail.Envelope{
			MailFrom:   "<sender@example.com>",
			Recipients: []string{"<user@example.net>"},
		},
		Raw: "From: <sender@example.com>\r\nTo: <user@example.net>\r\nSubject: test\r\n\r\nhi\r\n",
	}

	for _, addr := range []string{
		ln.Addr().String(),
		net.JoinHostPort("localhost", port),
		net.JoinHostPort("::ffff:127.0.0.1", port),
		net.JoinHostPort("64:ff9b::169.254.169.254", port),
	} {
		req.Address = addr
		_, err := client.Send(context.Background(), req)
		if err == nil {
			t.Fatalf("Send(%q) succeeded, want ErrDestinationBlocked", addr)
		}
		if !errors.Is(err, ErrDestinationBlocked) {
			t.Fatalf("Send(%q) err = %v, want ErrDestinationBlocked", addr, err)
		}
		var de *DeliveryError
		if !errors.As(err, &de) || de.Stage != StageDial {
			t.Fatalf("Send(%q) DeliveryError = %+v, want StageDial", addr, de)
		}
	}

	if got := accepted.Load(); got != 0 {
		t.Fatalf("listener received %d TCP connections, want 0", got)
	}
}

func TestClientBlocksDNSAnswerMixingPublicAndPrivateIPs(t *testing.T) {
	client, err := NewClient(ClientConfig{Identity: "mailx.example.com", DialTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var dialed atomic.Int32
	client.lookupIP = func(_ context.Context, _ string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("93.184.216.34"),
			netip.MustParseAddr("10.0.0.5"),
		}, nil
	}
	client.dialer = client.dialPublic(func(_ context.Context, _, _ string) (net.Conn, error) {
		dialed.Add(1)
		return nil, errors.New("should never dial")
	})

	_, err = client.Send(context.Background(), DeliveryRequest{
		Address: "mx.mixed.example:25",
		Envelope: mail.Envelope{
			MailFrom:   "<a@example.com>",
			Recipients: []string{"<b@example.net>"},
		},
		Raw: "Subject: hi\r\n\r\nbody\r\n",
	})
	if !errors.Is(err, ErrDestinationBlocked) {
		t.Fatalf("err = %v, want ErrDestinationBlocked", err)
	}
	if dialed.Load() != 0 {
		t.Fatalf("dialed %d times, want 0", dialed.Load())
	}
}

func TestClientPinsResolvedIPAgainstDNSRebinding(t *testing.T) {
	client, err := NewClient(ClientConfig{Identity: "mailx.example.com", DialTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var lookups atomic.Int32
	client.lookupIP = func(_ context.Context, _ string) ([]netip.Addr, error) {
		if lookups.Add(1) == 1 {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
		// Second lookup would rebind to loopback; dialPublic must never do a second lookup.
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	var dialedAddr string
	sentinel := errors.New("stopped after dial target check")
	client.dialer = client.dialPublic(func(_ context.Context, _, addr string) (net.Conn, error) {
		dialedAddr = addr
		return nil, sentinel
	})

	_, err = client.Send(context.Background(), DeliveryRequest{
		Address: "rebind.attacker.example:25",
		Envelope: mail.Envelope{
			MailFrom:   "<a@example.com>",
			Recipients: []string{"<b@example.net>"},
		},
		Raw: "Subject: hi\r\n\r\nbody\r\n",
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want sentinel", err)
	}
	if lookups.Load() != 1 {
		t.Fatalf("DNS lookups = %d, want 1", lookups.Load())
	}
	if dialedAddr != "93.184.216.34:25" {
		t.Fatalf("dialed address = %q, want validated IP literal 93.184.216.34:25", dialedAddr)
	}
}

// TestDialPublicGivesEachAddressAShareOfTheTime: if the first address drops
// packets, it must not use up the whole dial budget before the second,
// healthy address is tried.
func TestDialPublicGivesEachAddressAShareOfTheTime(t *testing.T) {
	c := &Client{lookupIP: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")}, nil
	}}
	base := func(ctx context.Context, _, address string) (net.Conn, error) {
		if strings.HasPrefix(address, "8.8.8.8:") {
			<-ctx.Done() // a black-holed address: waits until its time is up
			return nil, ctx.Err()
		}
		client, server := net.Pipe()
		server.Close()
		return client, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	conn, err := c.dialPublic(base)(ctx, "tcp", "mx.example:25")
	if err != nil {
		t.Fatalf("second, healthy address was never reached: %v", err)
	}
	conn.Close()
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("dial took %v: the first address used the whole budget", took)
	}
}
