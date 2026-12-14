package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ferousco-dev/mailx/cmd/mailxcli/internal/client"
	"github.com/Ferousco-dev/mailx/cmd/mailxcli/internal/config"
	"github.com/Ferousco-dev/mailx/internal/buildinfo"
)

// parse parses flags; -h prints help and is not an error.
func parse(fs *flag.FlagSet, args []string) (help bool, err error) {
	err = fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return true, nil
	}
	if err != nil {
		return false, usageError("see `" + fs.Name() + " -h`")
	}
	return false, nil
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" || arg == "help" }

const domainsUsage = `Usage:
  mailx domains list            Your domains and their state
  mailx domains add NAME        Add a domain and print the TXT record that proves you own it
  mailx domains verify NAME     Check the domain's DNS now

DKIM and SPF records are in the dashboard once the domain is verified.
`

func (a app) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("mailx "+name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	return fs
}

// client loads the saved settings and refuses to run without a key.
func (a app) client() (*client.Client, config.Config, error) {
	cfg, err := config.Load(a.env)
	if err != nil {
		return nil, cfg, err
	}
	if cfg.APIKey == "" {
		return nil, cfg, errors.New("not signed in. Run `mailx login` first, or set MAILX_API_KEY")
	}
	return client.New(cfg.APIURL, cfg.APIKey, "mailx-cli/"+buildinfo.Get().Version), cfg, nil
}

// ---------------------------------------------------------------- login --

func (a app) login(ctx context.Context, args []string) error {
	fs := a.flags("login")
	apiURL := fs.String("api-url", "", "MailX server address (default "+config.DefaultAPIURL+")")
	withKey := fs.Bool("with-key", false, "paste an API key instead of using the browser")
	noBrowser := fs.Bool("no-browser", false, "print the sign-in link instead of opening it")
	if help, err := parse(fs, args); help || err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usageError("login takes no arguments")
	}
	cfg, err := config.Load(a.env)
	if err != nil {
		return err
	}
	if *apiURL != "" {
		u, err := url.Parse(*apiURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return usageError("--api-url must look like https://api.example.com")
		}
		cfg.APIURL = strings.TrimRight(*apiURL, "/")
	}
	if *withKey {
		return a.loginWithKey(ctx, cfg)
	}
	return a.loginWithBrowser(ctx, cfg, !*noBrowser)
}

// loginWithBrowser is the device flow (DEC-260): the person approves in the
// browser, and this computer collects its own key. Nothing is pasted.
func (a app) loginWithBrowser(ctx context.Context, cfg config.Config, open bool) error {
	anon := client.New(cfg.APIURL, "", "mailx-cli/"+buildinfo.Get().Version)
	host, _ := os.Hostname()
	start, err := anon.StartLogin(ctx, host)
	if client.IsStatus(err, http.StatusNotFound) {
		return errors.New("this server does not offer browser sign-in. Use `mailx login --with-key`")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Your code: %s\n", start.UserCode)
	opened := false
	if open && a.openBrowser != nil {
		opened = a.openBrowser(start.VerificationURL) == nil
	}
	if opened {
		fmt.Fprintf(a.stdout, "Opened your browser. Check the code matches, then approve.\nIf nothing opened, go to %s\n", start.VerificationURL)
	} else {
		fmt.Fprintf(a.stdout, "Open this link, check the code matches, then approve:\n  %s\n", start.VerificationURL)
	}
	fmt.Fprintln(a.stdout, "Waiting for you to approve...")

	interval := time.Duration(start.Interval) * time.Second
	if interval < time.Second {
		interval = time.Second
	}
	expires := start.ExpiresIn
	if expires <= 0 {
		expires = 600
	}
	deadline := time.Duration(expires) * time.Second
	waited := time.Duration(0)
	for {
		if err := a.wait(ctx, interval); err != nil {
			return err
		}
		waited += interval
		got, err := anon.PollLogin(ctx, start.DeviceCode)
		switch code := client.ErrorCode(err); {
		case err == nil:
			cfg.APIKey = got.APIKey
			path, err := config.Save(a.env, cfg)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "Signed in to %s on %s. Key saved to %s (only you can read it).\n", got.TenantName, cfg.APIURL, path)
			return nil
		case code == "authorization_pending":
		case code == "slow_down":
			interval += 5 * time.Second
		case code == "access_denied":
			return errors.New("sign-in was denied in the browser")
		case code == "expired_token":
			return errors.New("the sign-in code expired. Run `mailx login` again")
		default:
			return err
		}
		if waited >= deadline {
			return errors.New("the sign-in code expired. Run `mailx login` again")
		}
	}
}

// loginWithKey asks for a key, so it stays out of shell history.
func (a app) loginWithKey(ctx context.Context, cfg config.Config) error {
	key, err := a.readSecret(ctx, "Paste your MailX API key: ")
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("no key entered")
	}
	c := client.New(cfg.APIURL, key, "mailx-cli/"+buildinfo.Get().Version)
	_, err = c.ListEmails(ctx, 1, "")
	readable := true
	switch {
	case client.IsStatus(err, http.StatusUnauthorized):
		return errors.New("that key was not accepted. Check you copied all of it")
	case client.IsStatus(err, http.StatusForbidden):
		readable = false // the key works but cannot read emails
	case err != nil:
		return err
	}
	cfg.APIKey = key
	path, err := config.Save(a.env, cfg)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Signed in to %s. Key saved to %s (only you can read it).\n", cfg.APIURL, path)
	if !readable {
		fmt.Fprintln(a.stdout, "Note: this key cannot read emails, so `mailx logs` will not work with it.")
	}
	return nil
}

func (a app) logout(args []string) error {
	if len(args) > 0 {
		return usageError("logout takes no arguments")
	}
	var revoked, revokeFailed bool
	// Revoke only the key saved by `mailx login`. MAILX_API_KEY may hold a
	// production key the developer did not mean to revoke.
	savedOnly := func(k string) string {
		if k == "MAILX_API_KEY" {
			return ""
		}
		return a.env(k)
	}
	if cfg, err := config.Load(savedOnly); err == nil && cfg.APIKey != "" {
		apiURL := cfg.APIURL
		if apiURL == "" {
			apiURL = config.DefaultAPIURL
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := client.New(apiURL, cfg.APIKey, "mailx-cli/"+buildinfo.Get().Version).Logout(ctx)
		cancel()
		switch {
		case err == nil || client.IsStatus(err, http.StatusUnauthorized):
			revoked = true
		default:
			revokeFailed = true
		}
	}
	path, err := config.Remove(a.env)
	if err != nil {
		return err
	}
	switch {
	case revoked:
		fmt.Fprintf(a.stdout, "Signed out and revoked API key. Removed %s.\n", path)
	case revokeFailed:
		fmt.Fprintf(a.stdout, "Removed %s. Could not reach server to revoke the key; revoke it in the dashboard.\n", path)
	default:
		fmt.Fprintf(a.stdout, "Signed out. Removed %s.\n", path)
	}
	if a.env("MAILX_API_KEY") != "" {
		fmt.Fprintln(a.stdout, "MAILX_API_KEY is still set in this shell.")
	}
	return nil
}

func (a app) whoami(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return usageError("whoami takes no arguments")
	}
	c, cfg, err := a.client()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Server: %s\nKey:    %s\n", cfg.APIURL, config.MaskKey(cfg.APIKey))
	_, err = c.ListEmails(ctx, 1, "")
	switch {
	case err == nil:
		fmt.Fprintln(a.stdout, "Status: signed in")
	case client.IsStatus(err, http.StatusForbidden):
		fmt.Fprintln(a.stdout, "Status: signed in (this key cannot read emails)")
	default:
		return err
	}
	return nil
}

// -------------------------------------------------------------- balance --

func (a app) balance(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return usageError("balance takes no arguments")
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	u, err := c.GetUsage(ctx)
	if err != nil {
		return err
	}
	if !u.Metered {
		fmt.Fprintln(a.stdout, "This server does not charge for email or count what you send.")
		return nil
	}
	fmt.Fprintf(a.stdout, "Balance:     %s emails (%s)\n", count(u.CreditEmails), dollars(u.CreditEmails))
	fmt.Fprintf(a.stdout, "Free today:  %s of %s left\n", count(u.FreeLeftToday), count(u.FreeDaily))
	fmt.Fprintf(a.stdout, "Sent today:  %s (limit %s a day)\n", count(u.UsedToday), count(u.DailyCap))
	if u.CreditEmails == 0 {
		fmt.Fprintln(a.stdout, "Top up from the dashboard to send past the free emails. $1 buys 1,000.")
	}
	return nil
}

// count formats n with thousands separators: 12345 -> "12,345".
func count(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

// dollars is the value of n emails at $1 per 1,000.
func dollars(n int64) string {
	return fmt.Sprintf("$%d.%02d", n/1000, (n%1000)/10)
}

// ----------------------------------------------------------------- send --

// listFlag collects a repeatable, comma-separated flag (--to a,b --to c).
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func (a app) send(ctx context.Context, args []string) error {
	fs := a.flags("send")
	var req client.SendRequest
	var to, cc, bcc listFlag
	var attachFiles, rawHeaders, rawTags multiFlag
	fs.StringVar(&req.From, "from", "", "sender, on a verified domain (required)")
	fs.Var(&to, "to", "recipient; repeat or separate with commas (required)")
	fs.Var(&cc, "cc", "copy recipient")
	fs.Var(&bcc, "bcc", "hidden copy recipient")
	fs.StringVar(&req.ReplyTo, "reply-to", "", "reply-to address")
	fs.StringVar(&req.Subject, "subject", "", "subject line")
	fs.StringVar(&req.Text, "text", "", "plain text body")
	fs.StringVar(&req.HTML, "html", "", "HTML body")
	htmlFile := fs.String("html-file", "", "read the HTML body from this file")
	fs.Var(&attachFiles, "attach", "attach a file (repeatable)")
	fs.Var(&rawHeaders, "header", "custom header as Name: Value (repeatable)")
	fs.Var(&rawTags, "tag", "email tag as name=value or name:value (repeatable)")
	if help, err := parse(fs, args); help || err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usageError(fmt.Sprintf("unexpected %q: put quotes around values with spaces, like --text \"hello world\"", fs.Arg(0)))
	}
	if *htmlFile != "" {
		if req.HTML != "" {
			return usageError("use --html or --html-file, not both")
		}
		b, err := os.ReadFile(*htmlFile)
		if err != nil {
			return fmt.Errorf("read --html-file: %w", err)
		}
		req.HTML = string(b)
	}
	for _, p := range attachFiles {
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read --attach %s: %w", p, err)
		}
		name := filepath.Base(p)
		ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		if mt, _, perr := mime.ParseMediaType(ct); perr == nil && mt != "" {
			ct = mt
		} else {
			ct = ""
		}
		req.Attachments = append(req.Attachments, client.Attachment{
			Filename:    name,
			Content:     base64.StdEncoding.EncodeToString(b),
			ContentType: ct,
		})
	}
	if len(rawHeaders) > 0 {
		req.Headers = make(map[string]string, len(rawHeaders))
		for _, h := range rawHeaders {
			k, v, ok := strings.Cut(h, ":")
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if !ok || k == "" {
				return usageError("each --header must be \"Name: Value\"")
			}
			req.Headers[k] = v
		}
	}
	for _, raw := range rawTags {
		k, v, ok := strings.Cut(raw, "=")
		if !ok {
			k, v, ok = strings.Cut(raw, ":")
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return usageError("each --tag must be name=value or name:value")
		}
		req.Tags = append(req.Tags, client.Tag{Name: k, Value: v})
	}
	req.To, req.Cc, req.Bcc = to, cc, bcc
	switch {
	case req.From == "":
		return usageError("--from is required")
	case len(req.To) == 0:
		return usageError("--to is required")
	case req.Text == "" && req.HTML == "" && len(req.Attachments) == 0:
		return usageError("add a body with --text, --html, --html-file or --attach")
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	e, err := c.Send(ctx, req, client.NewIdempotencyKey())
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Queued %s to %s. Watch it with `mailx logs --follow`.\n", e.ID, strings.Join(req.To, ", "))
	return nil
}

// ----------------------------------------------------------------- logs --

func (a app) logs(ctx context.Context, args []string) error {
	fs := a.flags("logs")
	limit := fs.Int("limit", 20, "how many recent emails to show (1-100)")
	follow := fs.Bool("follow", false, "keep watching for new delivery results")
	fs.BoolVar(follow, "f", false, "same as --follow")
	interval := fs.Duration("interval", 2*time.Second, "how often --follow checks")
	if help, err := parse(fs, args); help || err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usageError(fmt.Sprintf("unexpected %q", fs.Arg(0)))
	}
	if *limit < 1 || *limit > 100 {
		return usageError("--limit must be between 1 and 100")
	}
	if *interval < 500*time.Millisecond {
		return usageError("--interval must be at least 500ms")
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	if *follow {
		return a.follow(ctx, c, *interval)
	}
	page, err := c.ListEmails(ctx, *limit, "")
	if err != nil {
		return err
	}
	if len(page.Data) == 0 {
		fmt.Fprintln(a.stdout, "No emails yet.")
		return nil
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SENT\tSTATUS\tTO\tSUBJECT\tID")
	for _, e := range page.Data {
		subject := e.Subject
		if subject == "" && e.ContentDeleted {
			subject = "(deleted after delivery)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.CreatedAt.Local().Format("Jan 02 15:04"), e.Status,
			shorten(strings.Join(e.To, ", "), 32), shorten(subject, 40), e.ID)
	}
	return tw.Flush()
}

// followPages caps how far back one check reads, so a burst cannot make
// the CLI page through the whole log.
const followPages = 5

// followOverlap is how far behind the newest event each check looks again.
// An event's time is set when its database transaction starts, so one that
// commits a little late can appear behind events already shown; re-reading
// this window and skipping ids already printed catches it. Nothing bounds
// how long an event-writing transaction runs, so a commit later than this
// window can still be missed (RSK-053); `mailx logs` is the full record.
const followOverlap = 30 * time.Second

// follower remembers which recent events were already printed.
type follower struct {
	c      *client.Client
	seen   map[string]time.Time
	newest time.Time
}

func (a app) follow(ctx context.Context, c *client.Client, interval time.Duration) error {
	f := &follower{c: c, seen: map[string]time.Time{}}
	// Start from now: remember what is already in the window, print nothing.
	if _, _, err := f.check(ctx); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "Watching for delivery results. Press Ctrl+C to stop.")
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		fresh, complete, err := f.check(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case client.IsStatus(err, http.StatusUnauthorized), client.IsStatus(err, http.StatusForbidden):
			return err
		case err != nil:
			fmt.Fprintf(a.stderr, "mailx: %v (still watching)\n", err)
			continue
		}
		if !complete {
			fmt.Fprintln(a.stdout, "Many results arrived at once; some are not shown. Run `mailx logs` to see them.")
		}
		for _, e := range fresh {
			fmt.Fprintf(a.stdout, "%s  %-10s  %s\n", e.CreatedAt.Local().Format("15:04:05"), strings.TrimPrefix(e.Type, "email."), e.Data.EmailID)
		}
	}
}

// check reads events back to followOverlap before the newest one seen and
// returns those not printed before, oldest first. complete is false when
// the page cap stopped it while unseen events were still coming.
func (f *follower) check(ctx context.Context) ([]client.Event, bool, error) {
	var cutoff time.Time
	if !f.newest.IsZero() {
		cutoff = f.newest.Add(-followOverlap)
	}
	var fresh []client.Event
	cursor := ""
	complete := false
	for range followPages {
		page, err := f.c.ListEvents(ctx, 100, cursor)
		if err != nil {
			return nil, false, err
		}
		if cutoff.IsZero() && len(page.Data) > 0 {
			// First look: the window is measured from the newest event now.
			cutoff = page.Data[0].CreatedAt.Add(-followOverlap)
		}
		reachedCutoff := false
		for _, e := range page.Data {
			if e.CreatedAt.Before(cutoff) {
				reachedCutoff = true
				break
			}
			if _, ok := f.seen[e.ID]; !ok {
				fresh = append(fresh, e)
			}
		}
		if reachedCutoff || page.NextCursor == nil || *page.NextCursor == "" {
			complete = true
			break
		}
		cursor = *page.NextCursor
	}
	for _, e := range fresh {
		f.seen[e.ID] = e.CreatedAt
		if e.CreatedAt.After(f.newest) {
			f.newest = e.CreatedAt
		}
	}
	prune := f.newest.Add(-2 * followOverlap)
	for id, at := range f.seen {
		if at.Before(prune) {
			delete(f.seen, id)
		}
	}
	sort.SliceStable(fresh, func(i, j int) bool {
		if !fresh[i].CreatedAt.Equal(fresh[j].CreatedAt) {
			return fresh[i].CreatedAt.Before(fresh[j].CreatedAt)
		}
		return fresh[i].ID < fresh[j].ID
	})
	return fresh, complete, nil
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}

// -------------------------------------------------------------- domains --

func (a app) domains(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("use `mailx domains list`, `mailx domains add NAME` or `mailx domains verify NAME`")
	}
	sub, rest := args[0], args[1:]
	// Help never needs a sign-in.
	if isHelp(sub) || (len(rest) > 0 && isHelp(rest[0])) {
		fmt.Fprint(a.stdout, domainsUsage)
		return nil
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	switch sub {
	case "list", "ls":
		if len(rest) > 0 {
			return usageError("domains list takes no arguments")
		}
		ds, err := c.ListDomains(ctx)
		if err != nil {
			return err
		}
		if len(ds) == 0 {
			fmt.Fprintln(a.stdout, "No domains yet. Add one with `mailx domains add example.com`.")
			return nil
		}
		tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "DOMAIN\tSTATE\tID")
		for _, d := range ds {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", d.Name, d.OwnershipState, d.ID)
		}
		return tw.Flush()
	case "add":
		if len(rest) != 1 {
			return usageError("usage: mailx domains add NAME")
		}
		d, err := c.AddDomain(ctx, rest[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "Added %s. Publish these DNS records, then run `mailx domains verify %s`:\n\n", d.Name, d.Name)
		a.printRecords(d.Records)
		return nil
	case "verify":
		if len(rest) != 1 {
			return usageError("usage: mailx domains verify NAME")
		}
		d, err := a.findDomain(ctx, c, rest[0])
		if err != nil {
			return err
		}
		d, err = c.VerifyDomain(ctx, d.ID)
		if err != nil {
			return err
		}
		if d.VerifiedAt != nil {
			fmt.Fprintf(a.stdout, "%s is verified. You can send from it now.\n", d.Name)
			return nil
		}
		fmt.Fprintf(a.stdout, "%s is not verified yet (%s). DNS changes can take a while to show up. Check these records:\n\n", d.Name, d.OwnershipState)
		a.printRecords(d.Records)
		return nil
	default:
		return usageError(fmt.Sprintf("unknown domains command %q", sub))
	}
}

func (a app) findDomain(ctx context.Context, c *client.Client, name string) (client.Domain, error) {
	ds, err := c.ListDomains(ctx)
	if err != nil {
		return client.Domain{}, err
	}
	want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	for _, d := range ds {
		if d.Name == want || d.ID == name {
			return d, nil
		}
	}
	return client.Domain{}, fmt.Errorf("no domain named %s. Add it with `mailx domains add %s`", name, name)
}

func (a app) printRecords(rs []client.DNSRecord) {
	if len(rs) == 0 {
		fmt.Fprintln(a.stdout, "  (the server returned no records)")
		return
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  TYPE\tNAME\tVALUE")
	for _, r := range rs {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.Type, r.Name, r.Value)
	}
	_ = tw.Flush()
}

// ------------------------------------------------------------ terminal --

// readSecretTerminal turns off echo with stty while the key is typed, so it
// does not stay on screen. Without a terminal (a pipe) it just reads a line.
func readSecretTerminal(ctx context.Context, prompt string, in *os.File, out io.Writer) (string, error) {
	fmt.Fprint(out, prompt)
	if fi, err := in.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		cmd := exec.Command("stty", "-echo")
		cmd.Stdin = in
		if err := cmd.Run(); err != nil {
			fmt.Fprintln(out)
			return "", errors.New("could not hide your typing, so the key was not read. Set MAILX_API_KEY instead")
		}
		defer func() {
			cmd := exec.Command("stty", "echo")
			cmd.Stdin = in
			_ = cmd.Run()
			fmt.Fprintln(out)
		}()
	}
	type result struct {
		line string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		got <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		// The read stays blocked, but the deferred stty restores echo now
		// and the process exits right after.
		return "", ctx.Err()
	case r := <-got:
		if r.err != nil && !(errors.Is(r.err, io.EOF) && r.line != "") {
			if errors.Is(r.err, io.EOF) {
				return "", errors.New("no key entered")
			}
			return "", r.err
		}
		return r.line, nil
	}
}
