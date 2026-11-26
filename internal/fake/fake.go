package fake

import (
	"context"
	"fmt"
	"net/http"

	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// Credentials the fake accepts.
const (
	Username = "robot"
	Password = "secret"
)

// Fake is an in-memory Robot webservice.
type Fake struct {
	handler http.Handler
}

// New returns a fake that reports spec violations to onViolation; tests pass t.Errorf.
func New(ctx context.Context, onViolation func(error)) (*Fake, error) {
	doc, err := api.Load(ctx)
	if err != nil {
		return nil, err
	}
	doc.Servers = nil // match routes on whatever host the fake listens on
	router, err := legacy.NewRouter(doc)
	if err != nil {
		return nil, fmt.Errorf("routing the Robot API spec: %w", err)
	}

	mux := http.NewServeMux()
	return &Fake{
		handler: basicAuth(&validator{router: router, next: mux, onViolation: onViolation}),
	}, nil
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.handler.ServeHTTP(w, r)
}

// basicAuth rejects requests without the fake's credentials, as Robot does.
func basicAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != Username || pass != Password {
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}
