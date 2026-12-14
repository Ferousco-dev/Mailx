package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer is a tiny stand-in for the MailX API.
type fakeServer struct {
	mu       sync.Mutex
	key      string
	scopeOK  bool // false: valid key that cannot read emails (403)
	events   []map[string]any
	lastSend map[string]any
	lastIdem string
	verified bool
	calls    []string
	usage    map[string]any
	// browser login: polls left before approval, and how it ends
	loginPending int
	loginEnd     string // "approve", "deny" or "expire"
	loginPolls   int
	loginAuth    []string // Authorization headers seen on login routes
}

func (f *fakeServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		if strings.HasPrefix(r.URL.Path, "/v1/cli/login") {
			f.cliLogin(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+f.key {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"type":"authentication_error","code":"invalid_api_key","message":"invalid API key","request_id":"req_1"}}`)
			return
		}
		writeJSON := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/emails":
			if !f.scopeOK {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":{"type":"forbidden","code":"insufficient_scope","message":"no"}}`)
				return
			}
			writeJSON(map[string]any{"data": []map[string]any{
				{"id": "em_1", "to": []string{"b@example.com"}, "subject": "", "status": "delivered", "content_deleted": true, "created_at": "2026-12-12T10:00:00Z"},
			}, "next_cursor": nil})
		case "GET /v1/usage":
			writeJSON(f.usage)
		case "POST /v1/emails":
			f.lastIdem = r.Header.Get("Idempotency-Key")
			_ = json.NewDecoder(r.Body).Decode(&f.lastSend)
			w.WriteHeader(http.StatusAccepted)
			writeJSON(map[string]any{"id": "em_new", "status": "queued"})
		case "GET /v1/events":
			// newest first, like the real server
			out := make([]map[string]any, 0, len(f.events))
			for i := len(f.events) - 1; i >= 0; i-- {
				out = append(out, f.events[i])
			}
			if r.URL.Query().Get("limit") == "1" && len(out) > 1 {
				out = out[:1]
			}
			writeJSON(map[string]any{"data": out, "next_cursor": nil})
		case "GET /v1/domains":
			writeJSON(map[string]any{"data": []map[string]any{{"id": "dom_1", "name": "example.com", "ownership_state": "pending"}}, "next_cursor": nil})
		case "POST /v1/domains":
			writeJSON(map[string]any{"id": "dom_2", "name": "new.example", "ownership_state": "pending",
				"records": []map[string]any{{"type": "TXT", "name": "_mailx.new.example", "value": "mailx-verify=abc"}}})
		case "POST /v1/domains/dom_1/verify":
			d := map[string]any{"id": "dom_1", "name": "example.com", "ownership_state": "verified"}
			if f.verified {
				d["verified_at"] = "2026-12-12T10:00:00Z"
			}
			writeJSON(d)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"type":"not_found","code":"not_found","message":"no route"}}`)
		}
	})
}

// cliLogin fakes the device flow. Called with f.mu held.
func (f *fakeServer) cliLogin(w http.ResponseWriter, r *http.Request) {
	f.loginAuth = append(f.loginAuth, r.Header.Get("Authorization"))
	fail := func(code string) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"error":{"type":"invalid_request","code":%q,"message":"x"}}`, code)
	}
	switch r.URL.Path {
	case "/v1/cli/login":
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "dev_secret", "user_code": "BCDF-GHJK",
			"verification_url": "http://localhost:5173/cli?code=BCDF-GHJK", "expires_in": 600, "interval": 3})
	case "/v1/cli/login/token":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["device_code"] != "dev_secret" {
			fail("expired_token")
			return
		}
		f.loginPolls++
		if f.loginPolls <= f.loginPending {
			fail("authorization_pending")
			return
		}
		switch f.loginEnd {
		case "deny":
			fail("access_denied")
		case "expire":
			fail("expired_token")
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"api_key": f.key, "tenant_id": "t_1", "tenant_name": "Acme"})
		}
	}
}

func (f *fakeServer) addEvent(id, typ, emailID string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, map[string]any{"id": id, "type": typ, "created_at": at.Format(time.RFC3339Nano), "data": map[string]any{"email_id": emailID}})
}

// safeBuffer lets the follow loop write while the test reads.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *safeBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	t      *testing.T
	srv    *fakeServer
	url    string
	env    map[string]string
	out    *safeBuffer
	errOut *safeBuffer
	secret string
	opened []string // pages the CLI asked the browser to open
	waits  []time.Duration
}

func newRig(t *testing.T) *rig {
	f := &fakeServer{key: "mx_good_key_123456", scopeOK: true}
	ts := httptest.NewServer(f.handler())
	t.Cleanup(ts.Close)
	return &rig{t: t, srv: f, url: ts.URL, out: &safeBuffer{}, errOut: &safeBuffer{},
		env: map[string]string{"MAILX_CONFIG": filepath.Join(t.TempDir(), "config.json"), "MAILX_API_URL": ts.URL}}
}

func (r *rig) signedIn() *rig { r.env["MAILX_API_KEY"] = r.srv.key; return r }

func (r *rig) run(ctx context.Context, args ...string) int {
	a := app{
		env: func(k string) string { return r.env[k] }, stdin: strings.NewReader(""), stdout: r.out, stderr: r.errOut,
		readSecret:  func(context.Context, string) (string, error) { return r.secret + "\n", nil },
		openBrowser: func(u string) error { r.opened = append(r.opened, u); return nil },
		wait:        func(_ context.Context, d time.Duration) error { r.waits = append(r.waits, d); return nil },
	}
	return a.run(ctx, args)
}

func TestLoginRejectsBadKeyAndSavesNothing(t *testing.T) {
	r := newRig(t)
	r.secret = "mx_wrong"
	if code := r.run(context.Background(), "login", "--with-key"); code != 1 {
		t.Fatalf("exit = %d, want 1; stderr: %s", code, r.errOut)
	}
	if _, err := os.Stat(r.env["MAILX_CONFIG"]); !os.IsNotExist(err) {
		t.Fatal("a rejected key must not be saved")
	}
}

func TestLoginSavesGoodKeyOwnerOnly(t *testing.T) {
	r := newRig(t)
	r.secret = r.srv.key
	if code := r.run(context.Background(), "login", "--with-key"); code != 0 {
		t.Fatalf("exit = %d; stderr: %s", code, r.errOut)
	}
	fi, err := os.Stat(r.env["MAILX_CONFIG"])
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config not saved owner-only: %v %v", fi, err)
	}
	if strings.Contains(r.out.String(), r.srv.key) {
		t.Fatal("login must not print the key")
	}
	// whoami now works from the saved file, without MAILX_API_KEY.
	if code := r.run(context.Background(), "whoami"); code != 0 || !strings.Contains(r.out.String(), "Status: signed in") {
		t.Fatalf("whoami after login: exit %d, out %s, err %s", code, r.out, r.errOut)
	}
}

func TestLoginAcceptsKeyThatCannotReadEmails(t *testing.T) {
	r := newRig(t)
	r.srv.scopeOK = false
	r.secret = r.srv.key
	if code := r.run(context.Background(), "login", "--with-key"); code != 0 {
		t.Fatalf("exit = %d; stderr: %s", code, r.errOut)
	}
	if !strings.Contains(r.out.String(), "cannot read emails") {
		t.Fatalf("expected a note about the missing read permission, got %s", r.out)
	}
}

func TestCommandsWithoutKeyExplainHowToSignIn(t *testing.T) {
	r := newRig(t)
	if code := r.run(context.Background(), "logs"); code != 1 || !strings.Contains(r.errOut.String(), "mailx login") {
		t.Fatalf("exit %d, stderr %s", code, r.errOut)
	}
}

func TestSendPostsEmailWithIdempotencyKey(t *testing.T) {
	r := newRig(t).signedIn()
	code := r.run(context.Background(), "send", "--from", "a@example.com", "--to", "b@example.com,c@example.com", "--subject", "Hi", "--text", "hello")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, r.errOut)
	}
	if !strings.HasPrefix(r.srv.lastIdem, "cli-") {
		t.Errorf("Idempotency-Key = %q", r.srv.lastIdem)
	}
	to, _ := r.srv.lastSend["to"].([]any)
	if r.srv.lastSend["from"] != "a@example.com" || len(to) != 2 || r.srv.lastSend["text"] != "hello" {
		t.Errorf("sent body = %v", r.srv.lastSend)
	}
	if _, ok := r.srv.lastSend["html"]; ok {
		t.Error("empty html must be left out")
	}
	if !strings.Contains(r.out.String(), "em_new") {
		t.Errorf("output = %s", r.out)
	}
}

func TestSendNeedsFromToAndBody(t *testing.T) {
	for _, args := range [][]string{
		{"send", "--to", "b@example.com", "--text", "x"},
		{"send", "--from", "a@example.com", "--text", "x"},
		{"send", "--from", "a@example.com", "--to", "b@example.com"},
		// unquoted body: Go stops at "world", which would drop --subject
		{"send", "--from", "a@example.com", "--to", "b@example.com", "--text", "hello", "world", "--subject", "Important"},
	} {
		r := newRig(t).signedIn()
		if code := r.run(context.Background(), args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
		if len(r.srv.calls) != 0 {
			t.Errorf("%v: must not call the server, called %v", args, r.srv.calls)
		}
	}
}

func TestLogsShowsDeletedContentPlainly(t *testing.T) {
	r := newRig(t).signedIn()
	if code := r.run(context.Background(), "logs"); code != 0 {
		t.Fatalf("exit %d: %s", code, r.errOut)
	}
	out := r.out.String()
	if !strings.Contains(out, "delivered") || !strings.Contains(out, "(deleted after delivery)") {
		t.Errorf("logs output = %s", out)
	}
}

func TestFollowPrintsOnlyNewEventsOnceOldestFirst(t *testing.T) {
	r := newRig(t).signedIn()
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	r.srv.addEvent("ev_old", "email.queued", "em_old", base)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int)
	go func() { done <- r.run(ctx, "logs", "--follow", "--interval", "500ms") }()

	waitFor(t, func() bool { return strings.Contains(r.out.String(), "Watching") })
	r.srv.addEvent("ev_a", "email.queued", "em_a", base.Add(time.Second))
	r.srv.addEvent("ev_b", "email.delivered", "em_a", base.Add(2*time.Second))
	waitFor(t, func() bool { return strings.Contains(r.out.String(), "delivered") })
	time.Sleep(1200 * time.Millisecond) // two more polls: nothing must repeat
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("follow exit %d: %s", code, r.errOut)
	}
	out := r.out.String()
	if strings.Contains(out, "em_old") {
		t.Errorf("follow must not print events from before it started:\n%s", out)
	}
	if strings.Count(out, "queued") != 1 || strings.Count(out, "delivered") != 1 {
		t.Errorf("each new event must print exactly once:\n%s", out)
	}
	if strings.Index(out, "queued") > strings.Index(out, "delivered") {
		t.Errorf("events must print oldest first:\n%s", out)
	}
}

// An event whose transaction started earlier but committed later shows up
// behind one already printed; follow must still print it, once.
func TestFollowPrintsEventThatCommitsLate(t *testing.T) {
	r := newRig(t).signedIn()
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	r.srv.addEvent("ev_old", "email.queued", "em_old", base)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int)
	go func() { done <- r.run(ctx, "logs", "--follow", "--interval", "500ms") }()

	waitFor(t, func() bool { return strings.Contains(r.out.String(), "Watching") })
	r.srv.addEvent("ev_b", "email.delivered", "em_b", base.Add(2*time.Second))
	waitFor(t, func() bool { return strings.Contains(r.out.String(), "em_b") })
	// committed after ev_b was shown, but with an earlier time
	r.srv.addEvent("ev_a", "email.bounced", "em_a", base.Add(1*time.Second))
	waitFor(t, func() bool { return strings.Contains(r.out.String(), "em_a") })
	time.Sleep(1200 * time.Millisecond)
	cancel()
	<-done
	out := r.out.String()
	if strings.Count(out, "em_a") != 1 || strings.Count(out, "em_b") != 1 || strings.Contains(out, "em_old") {
		t.Errorf("want em_a and em_b once each and no em_old:\n%s", out)
	}
}

func TestDomainsAddPrintsRecordsAndVerifyFindsByName(t *testing.T) {
	r := newRig(t).signedIn()
	if code := r.run(context.Background(), "domains", "add", "new.example"); code != 0 {
		t.Fatalf("exit %d: %s", code, r.errOut)
	}
	if !strings.Contains(r.out.String(), "mailx-verify=abc") {
		t.Errorf("add must print the DNS record, got %s", r.out)
	}
	r.srv.verified = true
	if code := r.run(context.Background(), "domains", "verify", "Example.com."); code != 0 {
		t.Fatalf("exit %d: %s", code, r.errOut)
	}
	if !strings.Contains(r.out.String(), "example.com is verified") {
		t.Errorf("verify output = %s", r.out)
	}
}

func TestServerErrorsShowMessageAndRequestID(t *testing.T) {
	r := newRig(t)
	r.env["MAILX_API_KEY"] = "mx_wrong"
	if code := r.run(context.Background(), "domains", "list"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if e := r.errOut.String(); !strings.Contains(e, "invalid API key") || !strings.Contains(e, "req_1") {
		t.Errorf("stderr = %s", e)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	r := newRig(t)
	if code := r.run(context.Background(), "nope"); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSecretReadStopsOnCancel(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pw.Close()
	defer pr.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := readSecretTerminal(ctx, "key: ", pr, &bytes.Buffer{})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("secret read did not stop when cancelled")
	}
}

func TestSecretReadFromPipe(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	fmt.Fprint(pw, "mx_key\n")
	pw.Close()
	got, err := readSecretTerminal(context.Background(), "key: ", pr, &bytes.Buffer{})
	if err != nil || got != "mx_key\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestBalanceShowsCreditsAndFreeEmails(t *testing.T) {
	r := newRig(t).signedIn()
	r.srv.usage = map[string]any{"metered": true, "plan": "payg", "credit_emails": 12345, "used_today": 520,
		"free_daily": 500, "free_left_today": 0, "daily_cap": 20000}
	if code := r.run(context.Background(), "balance"); code != 0 {
		t.Fatalf("exit %d: %s", code, r.errOut)
	}
	out := r.out.String()
	for _, want := range []string{"12,345 emails ($12.34)", "0 of 500 left", "520 (limit 20,000 a day)"} {
		if !strings.Contains(out, want) {
			t.Errorf("balance output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Top up") {
		t.Errorf("top-up hint shown with credit left:\n%s", out)
	}
}

func TestBalanceOnEmptyAndUnmeteredServers(t *testing.T) {
	r := newRig(t).signedIn()
	r.srv.usage = map[string]any{"metered": true, "plan": "free", "credit_emails": 0, "used_today": 3,
		"free_daily": 500, "free_left_today": 497, "daily_cap": 500}
	if code := r.run(context.Background(), "balance"); code != 0 || !strings.Contains(r.out.String(), "Top up") {
		t.Fatalf("empty balance: exit %d, output %s", code, r.out)
	}
	r = newRig(t).signedIn()
	r.srv.usage = map[string]any{"metered": false, "used_today": 7}
	if code := r.run(context.Background(), "balance"); code != 0 || !strings.Contains(r.out.String(), "does not charge") {
		t.Fatalf("unmetered: exit %d, output %s", code, r.out)
	}
	if code := r.run(context.Background(), "balance", "extra"); code != 2 {
		t.Fatalf("balance with an argument: exit %d, want 2", code)
	}
}

func TestBrowserLoginOpensPageWaitsAndSavesKey(t *testing.T) {
	r := newRig(t)
	r.srv.loginPending = 2
	if code := r.run(context.Background(), "login"); code != 0 {
		t.Fatalf("exit = %d; stderr: %s", code, r.errOut)
	}
	if len(r.opened) != 1 || r.opened[0] != "http://localhost:5173/cli?code=BCDF-GHJK" {
		t.Fatalf("opened %v", r.opened)
	}
	out := r.out.String()
	if !strings.Contains(out, "BCDF-GHJK") || !strings.Contains(out, "Signed in to Acme") {
		t.Fatalf("output: %s", out)
	}
	if strings.Contains(out, r.srv.key) {
		t.Fatal("login must not print the key")
	}
	if r.srv.loginPolls != 3 || len(r.waits) != 3 || r.waits[0] != 3*time.Second {
		t.Fatalf("polls %d, waits %v", r.srv.loginPolls, r.waits)
	}
	// The login calls carry no credential: the CLI has none yet.
	for _, h := range r.srv.loginAuth {
		if h != "" {
			t.Fatalf("login route got Authorization %q", h)
		}
	}
	fi, err := os.Stat(r.env["MAILX_CONFIG"])
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config not saved owner-only: %v %v", fi, err)
	}
	if code := r.run(context.Background(), "whoami"); code != 0 || !strings.Contains(r.out.String(), "Status: signed in") {
		t.Fatalf("whoami after browser login: exit %d, err %s", code, r.errOut)
	}
}

func TestBrowserLoginDeniedOrExpiredSavesNothing(t *testing.T) {
	for _, end := range []string{"deny", "expire"} {
		r := newRig(t)
		r.srv.loginEnd = end
		if code := r.run(context.Background(), "login"); code != 1 {
			t.Fatalf("%s: exit = %d", end, code)
		}
		if _, err := os.Stat(r.env["MAILX_CONFIG"]); !os.IsNotExist(err) {
			t.Fatalf("%s: nothing should be saved", end)
		}
	}
}

func TestBrowserLoginNoBrowserPrintsLink(t *testing.T) {
	r := newRig(t)
	if code := r.run(context.Background(), "login", "--no-browser"); code != 0 {
		t.Fatalf("exit = %d; stderr: %s", code, r.errOut)
	}
	if len(r.opened) != 0 || !strings.Contains(r.out.String(), "http://localhost:5173/cli?code=BCDF-GHJK") {
		t.Fatalf("opened %v, out %s", r.opened, r.out)
	}
}

func TestOpenBrowserRefusesNonWebLinks(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "ssh://host", "http://", "-a Calculator"} {
		if err := openBrowser(u); err == nil {
			t.Fatalf("opened %q", u)
		}
	}
}

// The docs promise `--help` on every command, and help never needs a sign-in.
func TestEveryCommandHasHelpWithoutSignIn(t *testing.T) {
	for _, args := range [][]string{
		{"login", "--help"}, {"logout", "--help"}, {"whoami", "--help"}, {"balance", "--help"},
		{"send", "--help"}, {"logs", "--help"}, {"domains", "--help"}, {"domains", "add", "--help"},
		{"domains", "verify", "-h"}, {"domains", "list", "--help"}, {"update", "--help"}, {"help"}, {"version"},
	} {
		r := newRig(t) // not signed in
		if code := r.run(context.Background(), args...); code != 0 {
			t.Errorf("mailx %s: exit %d, stderr %q", strings.Join(args, " "), code, r.errOut)
		}
		if strings.Contains(r.errOut.String()+r.out.String(), "not signed in") {
			t.Errorf("mailx %s asked for a sign-in", strings.Join(args, " "))
		}
	}
}

func TestSendWithAttachAndHeaderFlags(t *testing.T) {
	r := newRig(t).signedIn()
	f1 := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(f1, []byte("hello attachment"), 0o600); err != nil {
		t.Fatal(err)
	}
	code := r.run(context.Background(), "send",
		"--from", "a@example.com", "--to", "b@example.com",
		"--subject", "Hi", "--text", "Body",
		"--attach", f1,
		"--header", "X-Custom: abc",
		"--header", "In-Reply-To: <m1@example.com>",
	)
	if code != 0 {
		t.Fatalf("send --attach exit %d: %s", code, r.errOut)
	}
	if r.srv.lastSend == nil {
		t.Fatal("expected POST /v1/emails to be called")
	}
	rawJSON, _ := json.Marshal(r.srv.lastSend)
	var got struct {
		Attachments []struct {
			Filename string `json:"filename"`
			Content  string `json:"content"`
		} `json:"attachments"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(rawJSON, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Filename != "report.txt" || got.Attachments[0].Content == "" {
		t.Fatalf("unexpected attachments payload: %+v", got.Attachments)
	}
	if got.Headers["X-Custom"] != "abc" || got.Headers["In-Reply-To"] != "<m1@example.com>" {
		t.Fatalf("unexpected headers payload: %+v", got.Headers)
	}
}
