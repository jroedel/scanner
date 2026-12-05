// Package health answers /healthz: whether this program is up, and which
// version it is.
//
// An update restart watches this answer to decide whether the new version
// came up (reconcile-checks' docs/10, "Rollback, twice over"), and the
// updating page's script watches it to know when to go back to Settings. In
// reconcile-checks it also re-checked the register's schema; Scanner has no
// database (docs/02-architecture.md), and its config was already read before
// the server could answer at all, so serving this is the whole proof.
package health

import "net/http"

// Handler answers 200 with "ok " and the version.
func Handler(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok " + version + "\n"))
	}
}
