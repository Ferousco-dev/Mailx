package emails

import (
	htmlpkg "html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/tracking"
)

// hrefPattern matches both valid HTML attribute-quoting styles
// (href="..." and href='...') - only recognizing double quotes would
// silently leave single-quoted links untracked.
var (
	hrefPattern      = regexp.MustCompile(`(?i)href\s*=\s*(?:"(https?://[^"]+)"|'(https?://[^']+)')`)
	bodyClosePattern = regexp.MustCompile(`(?i)</body>`)
)

func (h *EmailHandler) InjectTracking(tenantID, messageID, recipient, html string, trackOpens, trackClicks bool) (string, error) {
	if html == "" || h.TrackingSecret == nil || h.TrackingBaseURL == "" {
		return html, nil
	}
	now := time.Now().UTC()
	if h.now != nil {
		now = h.now().UTC()
	}
	exp := now.Add(tracking.DefaultTokenTTL).Unix()
	out := html
	if trackClicks {
		var rewriteErr error
		out = hrefPattern.ReplaceAllStringFunc(out, func(m string) string {
			if rewriteErr != nil {
				return m
			}
			sub := hrefPattern.FindStringSubmatch(m)
			raw := sub[1]
			if raw == "" {
				raw = sub[2]
			}
			// Decode HTML entities (such as &amp; in multi-parameter URLs) so
			// the redirect lands on the real query string rather than a
			// broken literal &amp;.
			decoded := htmlpkg.UnescapeString(raw)
			if strings.ContainsAny(decoded, "\r\n") {
				return m
			}
			parsed, perr := url.Parse(decoded)
			if perr != nil || parsed.Host == "" || (!strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https")) {
				return m
			}
			if strings.Contains(strings.ToLower(decoded), "unsubscribe") {
				return m
			}
			token, err := tracking.Sign(h.TrackingSecret, tracking.Payload{
				Kind:      tracking.KindClick,
				TenantID:  tenantID,
				MessageID: messageID,
				Recipient: recipient,
				URL:       decoded,
				ExpiresAt: exp,
			})
			if err != nil {
				rewriteErr = err
				return m
			}
			return `href="` + h.TrackingBaseURL + "/track/click/" + token + `"`
		})
		if rewriteErr != nil {
			return "", rewriteErr
		}
	}
	if trackOpens {
		token, err := tracking.Sign(h.TrackingSecret, tracking.Payload{
			Kind:      tracking.KindOpen,
			TenantID:  tenantID,
			MessageID: messageID,
			Recipient: recipient,
			ExpiresAt: exp,
		})
		if err != nil {
			return "", err
		}
		pixel := `<img src="` + h.TrackingBaseURL + "/track/open/" + token + `" width="1" height="1" alt="" style="display:none">`
		// Match directly on out (never strings.ToLower(out)) so Unicode
		// characters whose UTF-8 byte length changes on lowercasing cannot
		// shift the byte offset past len(out) or split a rune/tag.
		if matches := bodyClosePattern.FindAllStringIndex(out, -1); len(matches) > 0 {
			idx := matches[len(matches)-1][0]
			out = out[:idx] + pixel + out[idx:]
		} else {
			out += pixel
		}
	}
	return out, nil
}
