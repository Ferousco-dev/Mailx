package tracker

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/tracking"
)

const trackWriteTimeout = 2 * time.Second

var pixelGIF = []byte{0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21, 0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44, 0x01, 0x00, 0x3b}

type TrackHandler struct {
	DB     *database.DB
	Secret []byte
	Now    func() time.Time
}

func (h *TrackHandler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *TrackHandler) HandleOpen(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	p, err := tracking.VerifyAt(h.Secret, token, tracking.KindOpen, h.now())
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), trackWriteTimeout)
		_, _ = h.DB.RecordTrackingEvent(ctx, p.TenantID, p.MessageID, database.EventOpened, map[string]any{"recipient": p.Recipient})
		cancel()
	}
	w.Header().Set("Content-Type", "image/gif")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pixelGIF)
}

func (h *TrackHandler) HandleClick(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	p, err := tracking.VerifyAt(h.Secret, token, tracking.KindClick, h.now())
	if err != nil || !validRedirectURL(p.URL) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), trackWriteTimeout)
	_, _ = h.DB.RecordTrackingEvent(ctx, p.TenantID, p.MessageID, database.EventClicked, map[string]any{"recipient": p.Recipient, "url": p.URL})
	cancel()
	http.Redirect(w, r, p.URL, http.StatusFound)
}

func validRedirectURL(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")
}
