package tracker

import (
	"context"
	"html"
	"net/http"
	"strings"

	"github.com/Ferousco-dev/mailx/internal/tracking"
)

const unsubscribeCSP = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'"

// HandleUnsubscribeGet renders a plain confirmation page for a signed
// unsubscribe link. GET never mutates state so email link scanners and browser
// prefetchers cannot accidentally unsubscribe recipients.
func (h *TrackHandler) HandleUnsubscribeGet(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if _, err := tracking.VerifyAt(h.Secret, token, tracking.KindUnsubscribe, h.now()); err != nil {
		writeUnsubscribeHTML(w, http.StatusNotFound, "Invalid unsubscribe link",
			"This unsubscribe link is invalid or has expired.", "")
		return
	}
	action := "/unsubscribe/" + html.EscapeString(token)
	form := `<form method="POST" action="` + action + `"><button type="submit">Unsubscribe</button></form>`
	writeUnsubscribeHTML(w, http.StatusOK, "Unsubscribe",
		"Click the button below to stop receiving these emails.", form)
}

// HandleUnsubscribePost processes both RFC 8058 one-click POSTs
// (List-Unsubscribe=One-Click) and confirmation button clicks from the plain
// unsubscribe page. Single-use-safe and idempotent.
func (h *TrackHandler) HandleUnsubscribePost(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	p, err := tracking.VerifyAt(h.Secret, token, tracking.KindUnsubscribe, h.now())
	if err != nil {
		if wantsHTML(r) {
			writeUnsubscribeHTML(w, http.StatusNotFound, "Invalid unsubscribe link",
				"This unsubscribe link is invalid or has expired.", "")
		} else {
			http.Error(w, "invalid or expired unsubscribe link", http.StatusNotFound)
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), trackWriteTimeout)
	_, dbErr := h.DB.RecordUnsubscribe(ctx, p.TenantID, p.MessageID, p.Recipient, p.TopicID)
	cancel()
	if dbErr != nil {
		if wantsHTML(r) {
			writeUnsubscribeHTML(w, http.StatusInternalServerError, "Unsubscribe failed",
				"Could not process your request. Please try again later.", "")
		} else {
			http.Error(w, "could not process unsubscribe request", http.StatusInternalServerError)
		}
		return
	}
	if wantsHTML(r) {
		writeUnsubscribeHTML(w, http.StatusOK, "Unsubscribed",
			"You have been unsubscribed and will no longer receive these emails.", "")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("Unsubscribed.\n"))
}

func wantsHTML(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func writeUnsubscribeHTML(w http.ResponseWriter, status int, title, body, extraHTML string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", unsubscribeCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	page := `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` +
		html.EscapeString(title) + `</title><style>body{font-family:system-ui,-apple-system,sans-serif;max-width:480px;margin:64px auto;padding:0 20px;color:#111;line-height:1.5}h1{font-size:1.35rem;margin-bottom:.5rem}p{color:#444}button{margin-top:16px;padding:10px 18px;font-size:1rem;background:#111;color:#fff;border:0;border-radius:6px;cursor:pointer}</style></head><body><h1>` +
		html.EscapeString(title) + `</h1><p>` + html.EscapeString(body) + `</p>` + extraHTML + `</body></html>`
	_, _ = w.Write([]byte(page))
}
