package gist_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	webtest "github.com/thomiceli/opengist/internal/web/test"
)

// flashErrorsAfterRedirect returns the error flashes that a redirect response
// carries to the page it redirects to
func flashErrorsAfterRedirect(t *testing.T, s *webtest.Server, resp *http.Response) any {
	req := httptest.NewRequest("GET", resp.Header.Get("Location"), nil)
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "flash" {
			req.AddCookie(cookie)
		}
	}
	s.RawRequest(t, req, 200)
	flashes, _ := s.ContextData("flashErrors")
	return flashes
}

// TestEditMetadataURLTaken - the settings page can't give a gist the custom URL
// of another gist of the user, whatever its case, and then saves nothing
func TestEditMetadataURLTaken(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	s.Register(t, "thomas")
	s.Login(t, "thomas")
	s.Request(t, "POST", "/", url.Values{
		"title":   {"First"},
		"name":    {"file.txt"},
		"content": {"hello world"},
		"url":     {"first"},
	}, 302)
	_, second, _, _ := s.CreateGist(t, "0")
	s.Login(t, "thomas")

	reload := func() *db.Gist {
		gist, err := db.GetGistByID(strconv.FormatUint(uint64(second.ID), 10))
		require.NoError(t, err)
		return gist
	}

	resp := s.Request(t, "POST", "/thomas/"+second.Uuid+"/metadata", url.Values{
		"title":  {"Changed"},
		"url":    {"FIRST"},
		"topics": {"changed"},
	}, 302)
	require.Equal(t, "/thomas/"+second.Uuid+"/settings", resp.Header.Get("Location"))
	require.Equal(t, []interface{}{"This URL is already used by another of your gists"}, flashErrorsAfterRedirect(t, s, resp))

	gist := reload()
	require.Empty(t, gist.URL)
	require.Equal(t, "Test", gist.Title)
	require.ElementsMatch(t, []string{"hello", "opengist"}, gist.TopicsSlice())

	// When the save fails on the index, as when another request takes the URL
	// after the check, the topics are kept
	gist.URL = "FIRST"
	err := gist.Update()
	require.True(t, db.IsUniqueConstraintViolation(err), err)
	gist = reload()
	require.Empty(t, gist.URL)
	require.ElementsMatch(t, []string{"hello", "opengist"}, gist.TopicsSlice())

	// A gist keeps its own URL, in another case
	s.Request(t, "POST", "/thomas/first/metadata", url.Values{
		"title": {"First"},
		"url":   {"First"},
	}, 302)
	gist, err = db.GetGist("thomas", "first")
	require.NoError(t, err)
	require.Equal(t, "First", gist.URL)
}
