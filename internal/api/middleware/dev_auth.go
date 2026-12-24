package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/auth"
	"github.com/Togather-Foundation/server/internal/domain/developers"
	"github.com/google/uuid"
)

// DevAuthCookieName is the cookie name for developer authentication
const DevAuthCookieName = "dev_auth_token"

type contextKeyDeveloper string

const developerClaimsKey contextKeyDeveloper = "developerClaims"

// DevCookieAuth validates developer JWT tokens from cookies.
// This middleware is separate from AdminCookieAuth to prevent privilege escalation.
// It explicitly rejects tokens where type != "developer".
// jwtSecretKey should be derived using DeriveDeveloperJWTKey for proper domain separation.
func DevCookieAuth(jwtSecretKey []byte, lookupDeveloper func(context.Context, uuid.UUID) (*developers.Developer, error)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(jwtSecretKey) == 0 || lookupDeveloper == nil {
				writeDeveloperUnauthorized(w, r)
				return
			}

			// Reject Bearer tokens - developers must use cookies
			if strings.HasPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ") {
				writeDeveloperUnauthorized(w, r)
				return
			}

			// Read developer auth cookie
			cookie, err := r.Cookie(DevAuthCookieName)
			if err != nil || strings.TrimSpace(cookie.Value) == "" {
				writeDeveloperUnauthorized(w, r)
				return
			}

			// Validate developer token
			claims, err := auth.ValidateDeveloperToken(cookie.Value, jwtSecretKey)
			if err != nil {
				writeDeveloperUnauthorized(w, r)
				return
			}

			developer, err := lookupDeveloper(r.Context(), claims.DeveloperID)
			if err != nil || developer == nil || !developer.IsActive || developer.SessionVersion != claims.SessionVersion {
				writeDeveloperUnauthorized(w, r)
				return
			}

			// Add developer claims to context
			ctx := contextWithDeveloper(r.Context(), claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func writeDeveloperUnauthorized(w http.ResponseWriter, r *http.Request) {
	problem.Write(w, r, http.StatusUnauthorized, "https://sel.events/problems/unauthorized", "Unauthorized", nil, "",
		problem.WithDetail("A valid developer session is required."))
}

// contextWithDeveloper adds developer claims to a context
func contextWithDeveloper(ctx context.Context, claims *auth.DeveloperClaims) context.Context {
	return context.WithValue(ctx, developerClaimsKey, claims)
}

// ContextWithDeveloper adds developer claims to a context (exported for testing)
func ContextWithDeveloper(ctx context.Context, claims *auth.DeveloperClaims) context.Context {
	return contextWithDeveloper(ctx, claims)
}

// DeveloperFromContext retrieves developer claims from the request context.
// Returns nil if no developer claims are present.
func DeveloperFromContext(ctx context.Context) *auth.DeveloperClaims {
	if ctx == nil {
		return nil
	}
	if claims, ok := ctx.Value(developerClaimsKey).(*auth.DeveloperClaims); ok {
		return claims
	}
	return nil
}

// DeveloperClaims retrieves developer claims from the request.
// This is a convenience wrapper around DeveloperFromContext.
func DeveloperClaims(r *http.Request) *auth.DeveloperClaims {
	if r == nil {
		return nil
	}
	return DeveloperFromContext(r.Context())
}
