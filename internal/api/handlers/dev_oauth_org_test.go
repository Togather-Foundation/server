package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Togather-Foundation/server/internal/auth/oauth"
	"github.com/rs/zerolog"
)

type orgOAuthFake struct {
	allowed bool
	err     error
}

func (f orgOAuthFake) GenerateAuthURL(string) string                        { return "" }
func (f orgOAuthFake) ExchangeCode(context.Context, string) (string, error) { return "token", nil }
func (f orgOAuthFake) FetchUserProfile(context.Context, string) (*oauth.GitHubUser, error) {
	return &oauth.GitHubUser{ID: 42, Login: "user", Email: "user@example.com"}, nil
}
func (f orgOAuthFake) IsAllowedOrganization(context.Context, string) (bool, error) {
	return f.allowed, f.err
}

type orgAuditFake struct{ reason string }

func (*orgAuditFake) LogSuccess(string, string, string, string, string, map[string]string) {}
func (a *orgAuditFake) LogFailure(_, _, _ string, details map[string]string) {
	a.reason = details["reason"]
}

func TestGitHubCallbackOrganizationDenial(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"nonmember", nil}, {"API failure", errors.New("unavailable")}} {
		t.Run(tc.name, func(t *testing.T) {
			audit := &orgAuditFake{}
			// A nil service ensures account lookup or creation before denial would panic.
			handler := &DeveloperOAuthHandler{githubClient: orgOAuthFake{err: tc.err}, logger: zerolog.Nop(), auditLogger: audit}
			req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?state=state&code=code", nil)
			req.AddCookie(&http.Cookie{Name: "oauth_state", Value: "state"})
			rec := httptest.NewRecorder()
			handler.GitHubCallback(rec, req)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/dev/login?error=not_authorized" {
				t.Fatalf("unexpected response: %d %s", rec.Code, rec.Header().Get("Location"))
			}
			if audit.reason != "not_authorized" {
				t.Fatalf("audit reason = %q", audit.reason)
			}
			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name == "dev_auth_token" {
					t.Fatal("issued authentication cookie")
				}
			}
		})
	}
}
