package accounts

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/api/limits"
	"github.com/Ferousco-dev/mailx/internal/avatar"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/ratelimit"
)

// Uploads decode an image, which costs CPU: a few a minute per person is
// plenty for choosing a picture.
const (
	avatarUploadRate  = 1.0 / 20
	avatarUploadBurst = 6
)

// HandlePutAvatar stores the request body (a PNG, JPEG or GIF, at most
// avatar.MaxUploadBytes) as the caller's picture. The body is re-encoded;
// the original bytes are never kept or served.
func (h *DashboardHandler) HandlePutAvatar(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct != "image/png" && ct != "image/jpeg" && ct != "image/gif" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "upload a PNG, JPEG or GIF image"))
		return
	}
	img, err := avatar.Process(http.MaxBytesReader(w, r.Body, avatar.MaxUploadBytes+1))
	switch {
	case errors.Is(err, avatar.ErrTooLarge):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "image_too_large", "the picture must be at most 5 MB and 4096 x 4096 pixels"))
		return
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_image", "that file isn't a picture we can use; try a PNG or JPEG"))
		return
	}
	if _, err := h.DB.SetHumanAvatar(r.Context(), humanID, img); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to save the picture"))
		return
	}
	h.writeMe(w, r, humanID)
}

// HandleDeleteAvatar removes the caller's picture.
func (h *DashboardHandler) HandleDeleteAvatar(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	if err := h.DB.ClearHumanAvatar(r.Context(), humanID); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to remove the picture"))
		return
	}
	h.writeMe(w, r, humanID)
}

// HandleGetAvatar serves a stored picture by its random id. No sign-in:
// an <img> can't send the in-memory access token, and the id can't be
// guessed. Each upload gets a new id, so the response never changes and
// can be cached for good.
func (h *DashboardHandler) HandleGetAvatar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	img, err := h.DB.GetAvatarImage(r.Context(), id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load the picture"))
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "image/jpeg")
	hd.Set("Content-Length", strconv.Itoa(len(img)))
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Cache-Control", "public, max-age=31536000, immutable")
	hd.Set("Cross-Origin-Resource-Policy", "cross-origin")
	_, _ = w.Write(img)
}

// AvatarUploadLimitMiddleware caps picture uploads per person.
func AvatarUploadLimitMiddleware(a *limits.AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			humanID, _ := httpx.HumanIDFromContext(r.Context())
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "me:avatar:human:" + humanID, Rate: avatarUploadRate, Burst: avatarUploadBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Logger().Error("rate_limiter_unavailable", "route_class", "avatar_upload")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = limits.UnavailableRetryAfter
				httpx.WriteError(w, r, e)
			case !dec.Allowed:
				e := httpx.NewError(httpx.ErrRateLimited, "avatar_rate_limited", "too many picture uploads; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}
