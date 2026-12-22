package hooks_test

import (
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/git"
	"github.com/thomiceli/opengist/internal/hooks"
	"github.com/thomiceli/opengist/internal/ipc"
	webtest "github.com/thomiceli/opengist/internal/web/test"
)

// TestPostReceiveURLTaken - the url push option can't give a gist the custom URL
// of another gist of the user, and the other options still apply
func TestPostReceiveURLTaken(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	s.Register(t, "thomas")
	s.Login(t, "thomas")
	s.Request(t, "POST", "/", url.Values{
		"name":    {"file.txt"},
		"content": {"hello world"},
		"url":     {"first"},
	}, 302)
	_, pushed, _, _ := s.CreateGist(t, "0")

	reload := func() *db.Gist {
		gist, err := db.GetGistByID(strconv.FormatUint(uint64(pushed.ID), 10))
		require.NoError(t, err)
		return gist
	}
	push := func(opts map[string]string) string {
		gist := reload()
		refs := []ipc.HookRefUpdate{{OldRev: "1111111111111111111111111111111111111111", NewRev: "2222222222222222222222222222222222222222", RefName: "refs/heads/master"}}
		output, err := hooks.RunPostReceive(gist, git.RepositoryPath(gist.User.Username, gist.Uuid), "", refs, opts)
		require.NoError(t, err)
		return output
	}

	output := push(map[string]string{"url": "FIRST", "title": "Pushed"})
	require.Contains(t, output, `Gist URL "FIRST" is already used by another of your gists, ignored`)
	gist := reload()
	require.Empty(t, gist.URL)
	require.Equal(t, "Pushed", gist.Title)

	output = push(map[string]string{"url": "second"})
	require.Contains(t, output, "Gist URL set to /thomas/second.")
	require.Equal(t, "second", reload().URL)
}
