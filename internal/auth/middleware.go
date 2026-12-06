package auth

import (
	"context"
	"net/http"
	"strings"
)

type contextKey string

const userKey contextKey = "user"

// Middleware authenticates the request (Bearer token, or ?token= for WebSockets).
func Middleware(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := extractToken(r)
			if token == "" {
				writeErr(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			claims, err := ValidateToken(token, secret)
			if err != nil {
				writeErr(w, "invalid token", http.StatusUnauthorized)
				return
			}
			u := &User{Username: claims.Username, Name: claims.Name, Email: claims.Email, Role: claims.Role, Source: claims.Source}
			next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
		})
	}
}

// readOnlyPOST are POST endpoints that change nothing (they compute a preview).
var readOnlyPOST = map[string]bool{
	"/api/upgrades/options/preview": true,
}

// IsMutation reports whether the request can change state.
func IsMutation(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	case http.MethodPost:
		return !readOnlyPOST[r.URL.Path]
	}
	return true
}

// RequireAdminForChanges lets read-only users read everything and change nothing.
func RequireAdminForChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if IsMutation(r) && !GetUser(r).IsAdmin() {
			writeErr(w, "your role is read-only: this action needs the admin role", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAdmin restricts a route (also reads) to admins.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !GetUser(r).IsAdmin() {
			writeErr(w, "this page needs the admin role", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeErr(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"error":"` + strings.ReplaceAll(msg, `"`, `'`) + `"}`))
}

func extractToken(r *http.Request) string {
	if bearer := r.Header.Get("Authorization"); strings.HasPrefix(bearer, "Bearer ") {
		return strings.TrimPrefix(bearer, "Bearer ")
	}
	return r.URL.Query().Get("token") // WebSockets cannot set headers
}

func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, userKey, u)
}

// GetUser returns the authenticated user (nil when the route is public).
func GetUser(r *http.Request) *User {
	u, _ := r.Context().Value(userKey).(*User)
	return u
}

func GetUsername(r *http.Request) string {
	if u := GetUser(r); u != nil {
		return u.Username
	}
	return ""
}
