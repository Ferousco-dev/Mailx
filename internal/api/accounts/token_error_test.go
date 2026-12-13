package accounts

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/humanauth"
)

// Only a bad or ended session is 401. A failed session lookup is 503 so the
// web app keeps its refresh token through a database outage.
func TestWriteTokenError(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{humanauth.ErrInvalidToken, http.StatusUnauthorized},
		{errors.New("humanauth: check session: connection refused"), http.StatusServiceUnavailable},
	} {
		rec := httptest.NewRecorder()
		writeTokenError(rec, httptest.NewRequest("GET", "/v1/me", nil), c.err)
		if rec.Code != c.want {
			t.Fatalf("%v: want %d, got %d", c.err, c.want, rec.Code)
		}
	}
}
