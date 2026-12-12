// Package obs is the process logger and metrics bundle shared by the
// mailx command's wiring, config and admin packages. Both are observers only.
package obs

import (
	"log/slog"

	"github.com/Ferousco-dev/mailx/internal/observability"
)

type Obs struct {
	Log     *slog.Logger
	Metrics *observability.Metrics
}
