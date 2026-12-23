package gist_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/index"
	"github.com/thomiceli/opengist/internal/web/handlers"
	webtest "github.com/thomiceli/opengist/internal/web/test"
)

// TestPaginationPerPage - the lists paginated by pagination.per-page show that
// many items per page, link to the next page only when there is one, and the
// page after the last one is not found.
func TestPaginationPerPage(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	config.C.PaginationPerPage = 2
	defer func() {
		config.C.PaginationPerPage = 10
	}()

	for _, user := range []string{"thomas", "alice", "bob", "carol"} {
		s.Register(t, user)
	}

	s.Login(t, "thomas")
	gists := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		resp := s.Request(t, "POST", "/", url.Values{
			"title":   {"Test"},
			"name":    {"file.txt"},
			"content": {"hello"},
			"topics":  {"paging"},
			"private": {"0"},
		}, 302)
		gists = append(gists, resp.Header.Get("Location"))
	}

	// 2 more revisions for the first gist, 3 in total
	for _, content := range []string{"edited", "edited again"} {
		s.Request(t, "POST", gists[0]+"/edit", url.Values{
			"title":   {"Test"},
			"name":    {"file.txt"},
			"content": {content},
			"topics":  {"paging"},
		}, 302)
	}
	s.Logout()

	requirePages(t, s, "/-/all", "gists", 3)
	requirePages(t, s, "/thomas", "gists", 3)
	requirePages(t, s, "/-/topics/paging", "gists", 3)
	requirePages(t, s, gists[0]+"/revisions", "commits", 3)
	requirePages(t, s, "/-/users", "users", 4)

	// Indexing runs in the background.
	require.Eventually(t, func() bool {
		_, nbHits, _, err := index.SearchGists(index.SearchGistMetadata{Username: "thomas"}, 0, 1, 10)
		return err == nil && nbHits == 3
	}, 10*time.Second, 50*time.Millisecond)
	requirePages(t, s, "/-/search?q="+url.QueryEscape("user:thomas"), "gists", 3)

	// alice forks and likes every gist, bob and carol fork the first one.
	s.Login(t, "alice")
	for _, gist := range gists {
		s.Request(t, "POST", gist+"/fork", nil, 302)
		s.Request(t, "POST", gist+"/like", nil, 302)
	}
	for _, user := range []string{"bob", "carol"} {
		s.Login(t, user)
		s.Request(t, "POST", gists[0]+"/fork", nil, 302)
	}
	s.Logout()

	requirePages(t, s, gists[0]+"/forks", "forks", 3)
	requirePages(t, s, "/-/forked", "gists", 3)
	requirePages(t, s, "/alice/-/forked", "gists", 3)
	requirePages(t, s, "/-/liked", "gists", 3)
	requirePages(t, s, "/alice/-/liked", "gists", 3)

	// Without an index, search looks in gist titles and descriptions.
	indexType := config.C.Index
	config.C.Index = ""
	defer func() {
		config.C.Index = indexType
	}()
	s.Restart()
	requirePages(t, s, "/-/search?q=Test", "gists", 8)
}

// requirePages walks the pages of the list at uri, which holds total items
// stored in the template data under dataKey, and checks each page against
// pagination.per-page.
func requirePages(t *testing.T, s *webtest.Server, uri string, dataKey string, total int) {
	t.Helper()

	sep := "?"
	if strings.Contains(uri, "?") {
		sep = "&"
	}
	perPage := config.C.PaginationPerPage
	nbPages := (total + perPage - 1) / perPage

	for page := 1; page <= nbPages; page++ {
		pageURI := uri + sep + "page=" + strconv.Itoa(page)
		s.Request(t, "GET", pageURI, nil, 200)

		data, ok := s.ContextData(dataKey)
		require.True(t, ok, "%s: no %q in the template data", pageURI, dataKey)
		require.Len(t, data, min(perPage, total-(page-1)*perPage), pageURI)

		pagination, ok := s.ContextData("pagination")
		require.True(t, ok, "%s: no pagination in the template data", pageURI)
		require.Equal(t, page < nbPages, pagination.(handlers.PaginationParams).HasNext, "%s: link to the next page", pageURI)
	}

	s.Request(t, "GET", uri+sep+"page="+strconv.Itoa(nbPages+1), nil, 404)
}
