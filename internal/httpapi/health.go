package httpapi

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

func healthHandler(db *sql.DB) http.Handler {
	latest, versionErr := store.LatestVersion(store.Migrations)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		var version int
		err := db.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM schema_migrations").Scan(&version)
		w.Header().Set("Content-Type", "application/json")
		if versionErr != nil || err != nil || version != latest {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"status":"unavailable"}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
}
