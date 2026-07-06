// broker/internal/api/login.go
package api

import (
	"encoding/json"
	"net/http"

	"broker/internal/auth"
)

func loginHandler(issuer *auth.StubAuthenticator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Subject string `json:"subject"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Subject == "" {
			http.Error(w, "subject is required", http.StatusBadRequest)
			return
		}

		token, err := issuer.IssueToken(body.Subject)
		if err != nil {
			http.Error(w, "failed to issue token", http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"token": token})
	}
}
