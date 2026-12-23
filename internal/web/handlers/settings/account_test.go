package settings_test

import (
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/db"
	webtest "github.com/thomiceli/opengist/internal/web/test"
)

func TestDisableChangeUsernameEmail(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	getUser := func(t *testing.T, username string) *db.User {
		t.Helper()
		user, err := db.GetUserByUsername(username)
		require.NoError(t, err)
		return user
	}

	loginWithToken := func(t *testing.T, username string) string {
		t.Helper()
		s.Login(t, username)
		return s.CreateAccessToken(t, "settings", db.NoPermission, db.ReadWritePermission)
	}

	settingsPage := func(t *testing.T) string {
		t.Helper()
		resp := s.Request(t, "GET", "/-/settings", nil, 200)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(body)
	}

	// requireForms checks which forms the settings page shows
	requireForms := func(t *testing.T, username, email bool) {
		t.Helper()
		page := settingsPage(t)
		require.Equal(t, username, strings.Contains(page, `action="/-/settings/username"`), "username form")
		require.Equal(t, email, strings.Contains(page, `action="/-/settings/email"`), "email form")
	}

	// the first user is an admin: the option applies to them as well
	s.Register(t, "thomas")
	require.True(t, getUser(t, "thomas").IsAdmin)

	t.Run("username and email can be changed by default", func(t *testing.T) {
		s.Register(t, "alice")
		token := loginWithToken(t, "alice")

		s.Request(t, "POST", "/-/settings/email", url.Values{"email": {"alice@example.com"}}, 302)
		requireForms(t, true, true)
		// git accepts such an address, and commits are matched to users by email
		s.Request(t, "POST", "/-/settings/email", url.Values{"email": {"alice@laptop"}}, 302)
		require.Equal(t, "alice@laptop", getUser(t, "alice").Email)
		s.Request(t, "POST", "/-/settings/email", url.Values{"email": {"alice2@example.com"}}, 302)
		s.Request(t, "PUT", "/-/settings/username", url.Values{"username": {"alice2"}}, 302)
		require.Equal(t, "alice2@example.com", getUser(t, "alice2").Email)

		s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"username": "alice3", "email": "alice3@example.com"}, 200)
		require.Equal(t, "alice3@example.com", getUser(t, "alice3").Email)
	})

	config.C.DisableChangeUsernameEmail = true
	defer func() { config.C.DisableChangeUsernameEmail = false }()

	t.Run("username cannot be changed", func(t *testing.T) {
		token := loginWithToken(t, "thomas")
		requireForms(t, false, true)

		s.Request(t, "PUT", "/-/settings/username", url.Values{"username": {"mallory"}}, 302)
		s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"username": "mallory", "email": "mallory@example.com"}, 403)
		exists, err := db.UserExists("mallory")
		require.NoError(t, err)
		require.False(t, exists)
		require.Empty(t, getUser(t, "thomas").Email, "a refused request must not change the email")

		// sending the current username is not a change
		s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"username": "thomas"}, 200)
	})

	t.Run("email can only be set once", func(t *testing.T) {
		token := loginWithToken(t, "thomas")

		s.Request(t, "POST", "/-/settings/email", url.Values{"email": {"thomas@example.com"}}, 302)
		user := getUser(t, "thomas")
		require.Equal(t, "thomas@example.com", user.Email)
		requireForms(t, false, false)
		require.Contains(t, settingsPage(t), `value="thomas@example.com" disabled`, "the email must stay visible")

		// the last one has a long s, which Unicode case folding equates to an s
		for _, email := range []string{"mallory@example.com", "", "thoma\u017f@example.com"} {
			s.Request(t, "POST", "/-/settings/email", url.Values{"email": {email}}, 302)
			s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"email": email}, 403)
			require.Equal(t, "thomas@example.com", getUser(t, "thomas").Email)
			require.Equal(t, user.MD5Hash, getUser(t, "thomas").MD5Hash)
		}

		// sending the current email is not a change
		s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"email": "Thomas@example.com"}, 200)
		require.Equal(t, "thomas@example.com", getUser(t, "thomas").Email)
	})

	t.Run("email that can only be set once has to be valid", func(t *testing.T) {
		s.Register(t, "carol")
		token := loginWithToken(t, "carol")

		for _, email := range []string{"carol", "carol@laptop", " "} {
			s.Request(t, "POST", "/-/settings/email", url.Values{"email": {email}}, 302)
			require.Empty(t, getUser(t, "carol").Email)
		}
		for _, email := range []string{"carol", "carol@laptop"} {
			s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"email": email}, 422)
			require.Empty(t, getUser(t, "carol").Email)
		}

		s.Request(t, "POST", "/-/settings/email", url.Values{"email": {"Carol@Example.com"}}, 302)
		require.Equal(t, "carol@example.com", getUser(t, "carol").Email)
	})

	t.Run("email can only be set once through the API", func(t *testing.T) {
		s.Register(t, "bob")
		token := loginWithToken(t, "bob")

		s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"email": "bob@example.com"}, 200)
		s.APIRequest(t, "PATCH", "/api/user", token, map[string]string{"email": "mallory@example.com"}, 403)
		require.Equal(t, "bob@example.com", getUser(t, "bob").Email)
	})
}
