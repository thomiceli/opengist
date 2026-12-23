package v1_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/index"
	"github.com/thomiceli/opengist/internal/web/handlers/api/v1/types"
	webtest "github.com/thomiceli/opengist/internal/web/test"
)

// setupCreateGist registers "thomas" (after a stub admin), enables the API,
// and mints a token with full gist + user scope. Logs the user out before
// returning so requests go through the token-auth path.
func setupCreateGist(t *testing.T) (*webtest.Server, string) {
	s := webtest.Setup(t)
	t.Cleanup(func() { webtest.Teardown(t) })

	s.Register(t, "admin")
	s.Logout()
	s.Register(t, "thomas")
	s.Login(t, "thomas")

	tok := s.CreateAccessToken(t, "tok", db.ReadWritePermission, db.ReadPermission)
	s.Logout()
	return s, tok
}

// fileMap is the shape clients send for the request `files` map: filename →
// {"content": "..."}.
type fileMap = map[string]map[string]string

// TestUpdateGist_ChangeRenameDelete exercises the three PATCH operations in
// one go: rewrite a file's content, rename a file, and delete a file (via
// JSON null). The gist starts with three files; after the patch only the
// expected two should remain, with their expected names and contents.
func TestUpdateGist_ChangeRenameDelete(t *testing.T) {
	s, tok := setupCreateGist(t)

	id := createGistViaAPI(t, s, tok, map[string]interface{}{
		"visibility": "public",
		"files": fileMap{
			"a.txt": {"content": "alpha"},
			"b.txt": {"content": "beta"},
			"c.txt": {"content": "gamma"},
		},
	})

	// Patch:
	//   - a.txt → update content
	//   - b.txt → rename to renamed.txt (content preserved)
	//   - c.txt → delete (JSON null)
	// Sent as raw JSON because the entry-level `null` for delete doesn't
	// round-trip through a typed map[string]map[string]string.
	patch := `{
		"files": {
			"a.txt": {"content": "alpha v2"},
			"b.txt": {"filename": "renamed.txt"},
			"c.txt": null
		}
	}`

	_, raw := s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, patch, 200)
	var resp fullGist
	require.NoError(t, json.Unmarshal(raw, &resp), "response: %s", string(raw))

	// a.txt: content updated, name unchanged.
	require.Contains(t, resp.Files, "a.txt", "a.txt must still exist after content update")
	require.Equal(t, "alpha v2", resp.Files["a.txt"].Content, "a.txt content must reflect the patch")

	// b.txt: renamed, content preserved.
	require.NotContains(t, resp.Files, "b.txt", "old name b.txt must be gone after rename")
	require.Contains(t, resp.Files, "renamed.txt", "renamed.txt must appear")
	require.Equal(t, "beta", resp.Files["renamed.txt"].Content,
		"renamed file must keep its original content when only filename is set")

	// c.txt: deleted.
	require.NotContains(t, resp.Files, "c.txt", "c.txt must be deleted (set to null)")

	// Exactly the two expected files.
	require.Len(t, resp.Files, 2)
}

// createSeedGist makes a public gist with predictable title/description/files
// used by the PATCH metadata tests. Returns the gist's id.
func createSeedGist(t *testing.T, s *webtest.Server, tok string) string {
	return createGistViaAPI(t, s, tok, map[string]interface{}{
		"title":       "seed-title",
		"description": "seed-description",
		"visibility":  "public",
		"files":       fileMap{"a.txt": {"content": "seed"}},
	})
}

// TestUpdateGist_VisibilityChange - PATCHing only `visibility` changes the
// visibility and leaves title/description untouched.
func TestUpdateGist_VisibilityChange(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)

	_, raw := s.APIRequest(t, "PATCH", "/api/gists/"+id, tok,
		`{"visibility": "private"}`, 200)
	var resp fullGist
	require.NoError(t, json.Unmarshal(raw, &resp))

	require.Equal(t, "private", resp.Visibility)
	require.False(t, resp.Public)
	// Untouched fields.
	require.Equal(t, "seed-title", resp.Title)
	require.Equal(t, "seed-description", resp.Description)
}

// TestUpdateGist_VisibilityChangeUpdatesSearch - once a public gist is made
// unlisted or private through PATCH, anonymous search must stop listing it,
// and its search index entry must carry the new visibility.
func TestUpdateGist_VisibilityChangeUpdatesSearch(t *testing.T) {
	s, tok := setupCreateGist(t)

	for _, visibility := range []string{"unlisted", "private"} {
		t.Run(visibility, func(t *testing.T) {
			id := createSeedGist(t, s, tok)
			g, err := db.GetGistByUUID(id)
			require.NoError(t, err)

			// Indexing runs in the background.
			require.Eventually(t, func() bool { return anonymousIndexHasGist(g) }, 10*time.Second, 50*time.Millisecond)
			require.True(t, searchListsGist(t, s, g), "public gist must be listed before the change")

			s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"visibility": "`+visibility+`"}`, 200)

			require.False(t, searchListsGist(t, s, g), "%s gist must not be listed to anonymous users", visibility)
			require.Eventually(t, func() bool { return !anonymousIndexHasGist(g) }, 10*time.Second, 50*time.Millisecond,
				"index entry must be updated with the new visibility")
		})
	}
}

// searchListsGist reports whether the search page, requested with the
// server's current session, lists g.
func searchListsGist(t *testing.T, s *webtest.Server, g *db.Gist) bool {
	resp := s.Request(t, "GET", "/-/search?q="+url.QueryEscape("user:"+g.User.Username), nil, 200)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return strings.Contains(string(body), g.Uuid)
}

// anonymousIndexHasGist reports whether an anonymous query on the search index
// returns g.
func anonymousIndexHasGist(g *db.Gist) bool {
	ids, _, _, err := index.SearchGists(index.SearchGistMetadata{Username: g.User.Username}, 0, 1, 10)
	return err == nil && slices.Contains(ids, g.ID)
}

// TestUpdateGist_TitleChange - PATCHing only `title` changes the title and
// leaves description/visibility untouched.
func TestUpdateGist_TitleChange(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)

	_, raw := s.APIRequest(t, "PATCH", "/api/gists/"+id, tok,
		`{"title": "renamed-title"}`, 200)
	var resp fullGist
	require.NoError(t, json.Unmarshal(raw, &resp))

	require.Equal(t, "renamed-title", resp.Title)
	// Untouched fields.
	require.Equal(t, "seed-description", resp.Description)
	require.Equal(t, "public", resp.Visibility)
}

// TestUpdateGist_DescriptionChange - PATCHing only `description` changes the
// description (including overwriting with empty string) and leaves the rest
// alone.
func TestUpdateGist_DescriptionChange(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)

	_, raw := s.APIRequest(t, "PATCH", "/api/gists/"+id, tok,
		`{"description": "updated-description"}`, 200)
	var resp fullGist
	require.NoError(t, json.Unmarshal(raw, &resp))

	require.Equal(t, "updated-description", resp.Description)
	// Untouched fields.
	require.Equal(t, "seed-title", resp.Title)
	require.Equal(t, "public", resp.Visibility)
}

// storedTopics reads the gist's topics from the database.
func storedTopics(t *testing.T, g *db.Gist) []string {
	topics, err := g.GetTopics()
	require.NoError(t, err)
	return topics
}

// TestUpdateGist_KeepsTopics - a PATCH without `topics` keeps the gist's
// topics, here set from the web form, and GET returns them.
func TestUpdateGist_KeepsTopics(t *testing.T) {
	s, tok := setupCreateGist(t)
	_, g, _, _ := s.CreateGist(t, "0") // topics "hello opengist"
	want := []string{"hello", "opengist"}
	require.ElementsMatch(t, want, storedTopics(t, g))

	s.APIRequest(t, "PATCH", "/api/gists/"+g.Uuid, tok, `{"url": "kept-topics"}`, 200)
	require.ElementsMatch(t, want, storedTopics(t, g), "a PATCH of url must keep the topics")

	var resp fullGist
	s.APIRequestUnmarshal(t, "PATCH", "/api/gists/"+g.Uuid, tok, `{"title": "new-title"}`, &resp, 200)
	require.ElementsMatch(t, want, resp.Topics)
	require.ElementsMatch(t, want, storedTopics(t, g), "a PATCH of title must keep the topics")

	var got fullGist
	s.APIRequestUnmarshal(t, "GET", "/api/gists/"+g.Uuid, tok, nil, &got, 200)
	require.ElementsMatch(t, want, got.Topics)
	require.Equal(t, "kept-topics", got.SlugUrl)
	require.Equal(t, "new-title", got.Title)
}

// TestUpdateGist_NoAccess mirrors TestDeleteGist_NoAccess for the PATCH
// endpoint: anonymous → 401; authenticated non-owner gets 403 for
// public/unlisted gists (visible via GET so a 403 is honest) and 404 for
// private gists (existence stays hidden).
func TestUpdateGist_NoAccess(t *testing.T) {
	s := webtest.Setup(t)
	t.Cleanup(func() { webtest.Teardown(t) })
	s.Register(t, "admin")
	s.Logout()
	s.Register(t, "thomas")
	s.Register(t, "other")

	_, gPub, _, _ := s.CreateGistAs(t, "thomas", "0")
	_, gUnl, _, _ := s.CreateGistAs(t, "thomas", "1")
	_, gPriv, _, _ := s.CreateGistAs(t, "thomas", "2")

	s.Login(t, "other")
	otherTok := s.CreateAccessToken(t, "other-tok", db.ReadWritePermission, db.ReadPermission)
	s.Logout()

	// Minimal valid body - satisfies the "at least one field must be set"
	// guard so a 422 doesn't pre-empt the access-control check we're after.
	body := `{"description": "hacked", "url": "hacked", "topics": ["hacked"]}`

	cases := []struct {
		name string
		uuid string
		tok  string
		want int
	}{
		{"anon/public", gPub.Uuid, "", 401},
		{"anon/unlisted", gUnl.Uuid, "", 401},
		{"anon/private", gPriv.Uuid, "", 401},

		{"other/public", gPub.Uuid, otherTok, 403},
		{"other/unlisted", gUnl.Uuid, otherTok, 403},
		{"other/private", gPriv.Uuid, otherTok, 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s.APIRequest(t, "PATCH", "/api/gists/"+c.uuid, c.tok, body, c.want)
		})
	}

	// Reload each gist from the DB - nothing must have been touched.
	for _, want := range []*db.Gist{gPub, gUnl, gPriv} {
		got, err := db.GetGistByUUID(want.Uuid)
		require.NoError(t, err)
		require.NotEqual(t, "hacked", got.Description,
			"failed PATCH attempt mutated description on gist %s", want.Uuid)
		require.NotEqual(t, "hacked", got.URL,
			"failed PATCH attempt mutated url on gist %s", want.Uuid)
		require.NotContains(t, storedTopics(t, got), "hacked",
			"failed PATCH attempt mutated topics on gist %s", want.Uuid)
	}
}

// TestDeleteGist_NoAccess covers the failure-code semantics for callers who
// can't delete a gist. The route's apiRequireAuth catches missing tokens
// first (→ 401). When the caller is authenticated but not the owner, the
// handler returns:
//
//   - 403 for public / unlisted gists (existence already disclosed via GET)
//   - 404 for private gists (existence stays hidden)
func TestDeleteGist_NoAccess(t *testing.T) {
	s := webtest.Setup(t)
	t.Cleanup(func() { webtest.Teardown(t) })
	s.Register(t, "admin")
	s.Logout()
	s.Register(t, "thomas")
	s.Register(t, "other")

	// thomas owns one gist of each visibility.
	_, gPub, _, _ := s.CreateGistAs(t, "thomas", "0")
	_, gUnl, _, _ := s.CreateGistAs(t, "thomas", "1")
	_, gPriv, _, _ := s.CreateGistAs(t, "thomas", "2")

	// "other" has a write-scoped token (anything less would be 403'd by the
	// apiScope(ScopeGist, ReadWritePermission) middleware before reaching the
	// handler - uninteresting for these assertions).
	s.Login(t, "other")
	otherTok := s.CreateAccessToken(t, "other-tok", db.ReadWritePermission, db.ReadPermission)
	s.Logout()

	cases := []struct {
		name string
		uuid string
		tok  string
		want int
	}{
		// Anonymous (no token) is rejected by apiRequireAuth → 401 across
		// every visibility.
		{"anon/public", gPub.Uuid, "", 401},
		{"anon/unlisted", gUnl.Uuid, "", 401},
		{"anon/private", gPriv.Uuid, "", 401},

		// Authenticated non-owner: 403 when existence is already disclosed
		// (public + unlisted), 404 when it isn't (private).
		{"other/public", gPub.Uuid, otherTok, 403},
		{"other/unlisted", gUnl.Uuid, otherTok, 403},
		{"other/private", gPriv.Uuid, otherTok, 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s.APIRequest(t, "DELETE", "/api/gists/"+c.uuid, c.tok, nil, c.want)
		})
	}

	// All three gists should still be there - none of the failed deletes
	// touched DB or filesystem state.
	for _, g := range []*db.Gist{gPub, gUnl, gPriv} {
		_, err := db.GetGistByUUID(g.Uuid)
		require.NoError(t, err, "gist %s must still exist after failed delete attempts", g.Uuid)
	}
}

// TestUpdateGist_EmptyBody_422 - a PATCH with no actionable fields must
// 422 instead of silently no-opping (and bumping updated_at for nothing).
func TestUpdateGist_EmptyBody_422(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)

	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{}`, 422)
	// Same when only an empty files map is supplied - no actual change.
	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"files": {}}`, 422)
}

func TestCreateGist_NoAuth(t *testing.T) {
	s, _ := setupCreateGist(t)

	body := map[string]interface{}{
		"files": fileMap{"test.txt": {"content": "hello"}},
	}
	s.APIRequest(t, "POST", "/api/gists", "", body, 401)

	count, err := db.CountAll(db.Gist{})
	require.NoError(t, err)
	require.Equal(t, int64(0), count, "no gist must have been created")
}

func TestCreateGist(t *testing.T) {
	s, tok := setupCreateGist(t)

	tests := []struct {
		name              string
		body              interface{}
		expectedCode      int
		expectGistCreated bool
		expectedTitle     string
		expectedDesc      string
		expectedVis       string // "public"|"unlisted"|"private"
		expectedPublic    bool
		expectedFilenames []string
		expectedContents  map[string]string // filename → content
	}{
		{
			name:         "NoFiles",
			body:         map[string]interface{}{"title": "Test GistSimple"},
			expectedCode: 422,
		},
		{
			name: "EmptyContent",
			body: map[string]interface{}{
				"title": "Test GistSimple",
				"files": fileMap{"test.txt": {"content": ""}},
			},
			// Empty content is silently skipped; min=1 on Files then fails.
			expectedCode: 422,
		},
		{
			name: "TitleTooLong",
			body: map[string]interface{}{
				"title": strings.Repeat("a", 251),
				"files": fileMap{"test.txt": {"content": "hello"}},
			},
			expectedCode: 422,
		},
		{
			name: "DescriptionTooLong",
			body: map[string]interface{}{
				"description": strings.Repeat("a", 1001),
				"files":       fileMap{"test.txt": {"content": "hello"}},
			},
			expectedCode: 422,
		},
		{
			name: "FilenameTooLong",
			body: map[string]interface{}{
				"files": fileMap{strings.Repeat("a", 256) + ".txt": {"content": "hello"}},
			},
			expectedCode: 422,
		},
		{
			name: "UnknownVisibilityCoercesToPublic",
			body: map[string]interface{}{
				"visibility": "secret", // not a known string
				"files":      fileMap{"test.txt": {"content": "hello"}},
			},
			// db.ParseVisibility defaults unknown values to public - same as the
			// web form path. The API doesn't 422 on this.
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "test.txt",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"test.txt"},
			expectedContents:  map[string]string{"test.txt": "hello"},
		},
		{
			name: "Valid",
			body: map[string]interface{}{
				"title":      "My Test GistSimple",
				"visibility": "public",
				"files":      fileMap{"test.txt": {"content": "hello world"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "My Test GistSimple",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"test.txt"},
			expectedContents:  map[string]string{"test.txt": "hello world"},
		},
		{
			name: "AutoNamedFile",
			body: map[string]interface{}{
				"title":      "Auto Named",
				"visibility": "public",
				"files":      fileMap{"": {"content": "content without name"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Auto Named",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"gistfile1.txt"},
			expectedContents:  map[string]string{"gistfile1.txt": "content without name"},
		},
		{
			name: "MultipleFiles",
			body: map[string]interface{}{
				"title":      "Multi File GistSimple",
				"visibility": "public",
				"files": fileMap{
					"a.txt":    {"content": "content 1"},
					"file2.md": {"content": "content 2"},
				},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Multi File GistSimple",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"a.txt", "file2.md"},
			expectedContents: map[string]string{
				"a.txt":    "content 1",
				"file2.md": "content 2",
			},
		},
		{
			name: "NoTitle_FallsBackToFirstFilename",
			body: map[string]interface{}{
				"visibility": "public",
				"files":      fileMap{"readme.md": {"content": "# README"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "readme.md",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"readme.md"},
			expectedContents:  map[string]string{"readme.md": "# README"},
		},
		{
			name: "Unlisted",
			body: map[string]interface{}{
				"title":      "Unlisted GistSimple",
				"visibility": "unlisted",
				"files":      fileMap{"secret.txt": {"content": "secret content"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Unlisted GistSimple",
			expectedVis:       "unlisted",
			expectedPublic:    false,
			expectedFilenames: []string{"secret.txt"},
			expectedContents:  map[string]string{"secret.txt": "secret content"},
		},
		{
			name: "Private",
			body: map[string]interface{}{
				"title":      "Private GistSimple",
				"visibility": "private",
				"files":      fileMap{"secret.txt": {"content": "secret content"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Private GistSimple",
			expectedVis:       "private",
			expectedPublic:    false,
			expectedFilenames: []string{"secret.txt"},
			expectedContents:  map[string]string{"secret.txt": "secret content"},
		},
		{
			name: "FilenameWithUnicode",
			body: map[string]interface{}{
				"title":      "Unicode Filename",
				"visibility": "public",
				"files":      fileMap{"文件.txt": {"content": "hello world"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Unicode Filename",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"文件.txt"},
			expectedContents:  map[string]string{"文件.txt": "hello world"},
		},
		{
			name: "FilenamePathTraversal",
			body: map[string]interface{}{
				"title":      "Path Traversal",
				"visibility": "public",
				"files":      fileMap{"../../../etc/passwd": {"content": "malicious"}},
			},
			// CleanTreePathName strips path separators, leaving just the base name.
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Path Traversal",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"passwd"},
			expectedContents:  map[string]string{"passwd": "malicious"},
		},
		{
			name: "EmptyAndValidContent",
			body: map[string]interface{}{
				"title":      "Mixed Content",
				"visibility": "public",
				"files": fileMap{
					"empty.txt":      {"content": ""},
					"valid.txt":      {"content": "valid content"},
					"also-empty.txt": {"content": ""},
				},
			},
			// Empty-content entries are dropped; only valid.txt survives.
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Mixed Content",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"valid.txt"},
			expectedContents:  map[string]string{"valid.txt": "valid content"},
		},
		{
			name: "ContentMultibyteUnicode",
			body: map[string]interface{}{
				"title":      "Unicode Content",
				"visibility": "public",
				"files":      fileMap{"unicode.txt": {"content": "Hello 世界 🌍 Привет"}},
			},
			expectedCode:      201,
			expectGistCreated: true,
			expectedTitle:     "Unicode Content",
			expectedVis:       "public",
			expectedPublic:    true,
			expectedFilenames: []string{"unicode.txt"},
			expectedContents:  map[string]string{"unicode.txt": "Hello 世界 🌍 Привет"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, body := s.APIRequest(t, "POST", "/api/gists", tok, tt.body, tt.expectedCode)

			if !tt.expectGistCreated {
				return
			}

			var resp types.Gist
			require.NoError(t, json.Unmarshal(body, &resp), "response body: %s", string(body))

			require.Equal(t, tt.expectedTitle, resp.Title, "title mismatch")
			require.Equal(t, tt.expectedVis, resp.Visibility, "visibility mismatch")
			require.Equal(t, tt.expectedPublic, resp.Public, "public bool mismatch")
			require.Equal(t, "thomas", resp.Owner.Login, "owner mismatch")
			require.NotEmpty(t, resp.ID, "gist UUID must be set in response")

			// Location header: required on 201.
			require.NotEmpty(t, w.Header().Get("Location"), "Location header missing")
			require.Contains(t, w.Header().Get("Location"), "/api/gists/"+resp.ID)

			// Files map keyed by filename.
			require.Len(t, resp.Files, len(tt.expectedFilenames), "file count mismatch")
			for _, name := range tt.expectedFilenames {
				require.Contains(t, resp.Files, name, "expected file %s missing from response", name)
			}
			for name, want := range tt.expectedContents {
				require.Equal(t, want, resp.Files[name].Content, "content mismatch for file %s", name)
			}

			// Verify the gist actually landed in the DB.
			saved, err := db.GetGistByUUID(resp.ID)
			require.NoError(t, err)
			require.Equal(t, "thomas", saved.User.Username)
			require.Equal(t, tt.expectedTitle, saved.Title)
			require.Equal(t, len(tt.expectedFilenames), saved.NbFiles)
		})
	}
}

// TestCreateGist_URLAndTopics - `url` sets the custom URL, trimmed like the web
// form's, which slug_url and html_url then use, and `topics` sets the topics.
// The limits are the web form's: a 32-character URL and 10 topics, one of them
// 50 characters long, are accepted (see invalidURLAndTopics for one more).
func TestCreateGist_URLAndTopics(t *testing.T) {
	s, tok := setupCreateGist(t)

	body := map[string]interface{}{
		"title":      "URL and Topics",
		"url":        "  my-test-gist  ",
		"topics":     []string{"go", "api", "testing"},
		"visibility": "public",
		"files": fileMap{
			"test.txt": {"content": "hello"},
		},
	}

	_, raw := s.APIRequest(t, "POST", "/api/gists", tok, body, 201)

	var got types.Gist
	require.NoError(t, json.Unmarshal(raw, &got))

	require.Equal(t, "my-test-gist", got.SlugUrl)
	require.True(t, strings.HasSuffix(got.HTMLUrl, "/thomas/my-test-gist"), "html_url: %s", got.HTMLUrl)
	require.ElementsMatch(t, []string{"go", "api", "testing"}, got.Topics)

	saved, err := db.GetGistByUUID(got.ID)
	require.NoError(t, err)
	require.Equal(t, "my-test-gist", saved.URL)
	require.ElementsMatch(t, []string{"go", "api", "testing"}, storedTopics(t, saved))

	customURL := strings.Repeat("u", 32)
	topics := []string{strings.Repeat("t", 50), "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10"}
	id := createGistViaAPI(t, s, tok, map[string]interface{}{
		"url":    customURL,
		"topics": topics,
		"files":  fileMap{"a.txt": {"content": "a"}},
	})
	saved, err = db.GetGistByUUID(id)
	require.NoError(t, err)
	require.Equal(t, customURL, saved.URL)
	require.ElementsMatch(t, topics, storedTopics(t, saved))
}

// invalidFieldCase is a request body holding one value the web form refuses.
type invalidFieldCase struct {
	name string
	body map[string]interface{}
}

// invalidURLAndTopics are `url` and `topics` values the web form refuses.
// Topics are checked one by one: joined with spaces, "foo bar" would pass as
// two topics and an empty topic would vanish.
var invalidURLAndTopics = []invalidFieldCase{
	{"URLWithUnderscore", map[string]interface{}{"url": "my_notes"}},
	{"URLWithSpace", map[string]interface{}{"url": "my notes"}},
	{"URLTooLong", map[string]interface{}{"url": strings.Repeat("u", 33)}},
	{"EmptyTopic", map[string]interface{}{"topics": []string{"go", ""}}},
	{"TopicWithSpace", map[string]interface{}{"topics": []string{"foo bar"}}},
	{"TopicWithSurroundingSpace", map[string]interface{}{"topics": []string{" go"}}},
	{"TopicWithTab", map[string]interface{}{"topics": []string{"foo\tbar"}}},
	// Both halves are short enough, the whole doesn't fit the varchar(50)
	// column on postgres and mysql.
	{"LongTopicWithSpace", map[string]interface{}{"topics": []string{strings.Repeat("a", 30) + " " + strings.Repeat("b", 30)}}},
	{"TopicTooLong", map[string]interface{}{"topics": []string{strings.Repeat("t", 51)}}},
	{"TooManyTopics", map[string]interface{}{"topics": []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11"}}},
	{"TopicWithInvalidCharacter", map[string]interface{}{"topics": []string{"c++"}}},
}

// TestCreateGist_InvalidURLAndTopics - a custom URL or topics the web form
// would refuse get a 422, and no gist is created.
func TestCreateGist_InvalidURLAndTopics(t *testing.T) {
	s, tok := setupCreateGist(t)

	for _, c := range invalidURLAndTopics {
		t.Run(c.name, func(t *testing.T) {
			body := map[string]interface{}{"files": fileMap{"a.txt": {"content": "a"}}}
			maps.Copy(body, c.body)
			s.APIRequest(t, "POST", "/api/gists", tok, body, 422)
		})
	}

	count, err := db.CountAll(db.Gist{})
	require.NoError(t, err)
	require.Zero(t, count, "no gist must have been created")
}

// gistWithURL is a create body for a gist with the given custom URL.
func gistWithURL(customURL string) map[string]interface{} {
	return map[string]interface{}{
		"url":   customURL,
		"files": fileMap{"a.txt": {"content": "a"}},
	}
}

// TestCreateGist_URLTaken - a custom URL already used by another gist of the
// caller, in any case, gets a 422: the links of the new gist would open the
// other one. Another user can use the same URL.
func TestCreateGist_URLTaken(t *testing.T) {
	s, tok := setupCreateGist(t)
	createGistViaAPI(t, s, tok, gistWithURL("taken-url"))

	s.APIRequest(t, "POST", "/api/gists", tok, gistWithURL("Taken-URL"), 422)
	count, err := db.CountAll(db.Gist{})
	require.NoError(t, err)
	require.Equal(t, int64(1), count, "the second gist must not have been created")

	s.Register(t, "other")
	otherTok := apiTokenFor(t, s, "other", db.ReadWritePermission)
	id := createGistViaAPI(t, s, otherTok, gistWithURL("taken-url"))
	g, err := db.GetGistByUUID(id)
	require.NoError(t, err)
	require.Equal(t, "taken-url", g.URL)
}

// TestUpdateGist_URLAndTopics - the owner sets the custom URL and topics of a
// gist of any visibility. The URL is trimmed, a repeated topic is kept once,
// and the other fields are left alone.
func TestUpdateGist_URLAndTopics(t *testing.T) {
	s, tok := setupCreateGist(t)

	for _, visibility := range []string{"public", "unlisted", "private"} {
		t.Run(visibility, func(t *testing.T) {
			id := createGistViaAPI(t, s, tok, map[string]interface{}{
				"title":       "seed-title",
				"description": "seed-description",
				"visibility":  visibility,
				"files":       fileMap{"a.txt": {"content": "seed"}},
			})
			customURL := "my-" + visibility + "-gist"

			var resp fullGist
			s.APIRequestUnmarshal(t, "PATCH", "/api/gists/"+id, tok,
				`{
					"url": " `+customURL+` ",
					"topics": ["go", "api", "go"]
				}`, &resp, 200)

			require.Equal(t, customURL, resp.SlugUrl)
			require.True(t, strings.HasSuffix(resp.HTMLUrl, "/thomas/"+customURL), "html_url: %s", resp.HTMLUrl)
			require.ElementsMatch(t, []string{"go", "api"}, resp.Topics)

			// Existing fields remain unchanged.
			require.Equal(t, "seed-title", resp.Title)
			require.Equal(t, "seed-description", resp.Description)
			require.Equal(t, visibility, resp.Visibility)

			g, err := db.GetGistByUUID(id)
			require.NoError(t, err)
			require.Equal(t, customURL, g.URL)
			require.ElementsMatch(t, []string{"go", "api"}, storedTopics(t, g))
		})
	}
}

// TestUpdateGist_InvalidFields - a PATCH setting a value the web form would
// refuse gets a 422 and leaves the gist as it was: url and topics as on
// create, and title and description, checked even when `files` is absent.
func TestUpdateGist_InvalidFields(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createGistViaAPI(t, s, tok, map[string]interface{}{
		"title":       "seed-title",
		"description": "seed-description",
		"url":         "seed-url",
		"topics":      []string{"seed"},
		"files":       fileMap{"a.txt": {"content": "seed"}},
	})

	cases := append(slices.Clone(invalidURLAndTopics),
		invalidFieldCase{"TitleTooLong", map[string]interface{}{"title": strings.Repeat("a", 251)}},
		invalidFieldCase{"DescriptionTooLong", map[string]interface{}{"description": strings.Repeat("a", 1001)}},
	)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, c.body, 422)
		})
	}

	g, err := db.GetGistByUUID(id)
	require.NoError(t, err)
	require.Equal(t, "seed-title", g.Title)
	require.Equal(t, "seed-description", g.Description)
	require.Equal(t, "seed-url", g.URL)
	require.Equal(t, []string{"seed"}, storedTopics(t, g))
}

// TestUpdateGist_ValidatesOnlyPresentFields - a PATCH validates the fields it
// sets, not the stored ones. Push-to-create stores the pushed name as the URL
// without validating it (e.g. my_notes): such a gist can still be edited, but
// a PATCH can't set such a URL.
func TestUpdateGist_ValidatesOnlyPresentFields(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)

	g, err := db.GetGistByUUID(id)
	require.NoError(t, err)
	g.URL = "my_notes"
	require.NoError(t, g.UpdateNoTimestamps())

	var resp fullGist
	s.APIRequestUnmarshal(t, "PATCH", "/api/gists/"+id, tok, `{"title": "new-title"}`, &resp, 200)
	require.Equal(t, "new-title", resp.Title)
	require.Equal(t, "my_notes", resp.SlugUrl)
	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"files": {"a.txt": {"content": "v2"}}}`, 200)

	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"url": "my_notes"}`, 422)
	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"title": "other-title", "url": "my notes"}`, 422)

	g, err = db.GetGistByUUID(id)
	require.NoError(t, err)
	require.Equal(t, "my_notes", g.URL)
	require.Equal(t, "new-title", g.Title)
}

// TestUpdateGist_ClearURLAndTopics - `"url": ""` removes the custom URL, so
// the gist is identified by its UUID again, and `"topics": []` removes the
// topics. Each leaves the other alone.
func TestUpdateGist_ClearURLAndTopics(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createGistViaAPI(t, s, tok, map[string]interface{}{
		"url":    "to-clear",
		"topics": []string{"go", "api"},
		"files":  fileMap{"a.txt": {"content": "a"}},
	})

	var resp fullGist
	s.APIRequestUnmarshal(t, "PATCH", "/api/gists/"+id, tok, `{"url": ""}`, &resp, 200)
	require.Equal(t, id, resp.SlugUrl)
	require.ElementsMatch(t, []string{"go", "api"}, resp.Topics)
	g, err := db.GetGistByUUID(id)
	require.NoError(t, err)
	require.Empty(t, g.URL)
	require.ElementsMatch(t, []string{"go", "api"}, storedTopics(t, g))

	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"url": "to-clear"}`, 200)
	resp = fullGist{}
	s.APIRequestUnmarshal(t, "PATCH", "/api/gists/"+id, tok, `{"topics": []}`, &resp, 200)
	require.Empty(t, resp.Topics)
	require.Equal(t, "to-clear", resp.SlugUrl)
	g, err = db.GetGistByUUID(id)
	require.NoError(t, err)
	require.Empty(t, storedTopics(t, g))
	require.Equal(t, "to-clear", g.URL)
}

// TestUpdateGist_ResponseTopicsAsStored - the PATCH response lists the topics
// as the database stored them, like GET: MySQL collations store topics that
// differ only by case once.
func TestUpdateGist_ResponseTopicsAsStored(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)

	var resp fullGist
	s.APIRequestUnmarshal(t, "PATCH", "/api/gists/"+id, tok, `{"topics": ["Go", "go"]}`, &resp, 200)
	g, err := db.GetGistByUUID(id)
	require.NoError(t, err)
	stored := storedTopics(t, g)
	require.NotEmpty(t, stored)
	require.ElementsMatch(t, stored, resp.Topics)

	var got fullGist
	s.APIRequestUnmarshal(t, "GET", "/api/gists/"+id, tok, nil, &got, 200)
	require.ElementsMatch(t, stored, got.Topics)
}

// TestUpdateGist_URLTaken - a PATCH to a custom URL already used by another
// gist of the caller, in any case, gets a 422 and changes nothing. The gist's
// own URL, in any case, and a URL used by another user are accepted.
func TestUpdateGist_URLTaken(t *testing.T) {
	s, tok := setupCreateGist(t)
	first := createGistViaAPI(t, s, tok, gistWithURL("taken-url"))
	second := createGistViaAPI(t, s, tok, gistWithURL("second-url"))

	s.APIRequest(t, "PATCH", "/api/gists/"+second, tok, `{"url": "TAKEN-url", "title": "x"}`, 422)
	g, err := db.GetGistByUUID(second)
	require.NoError(t, err)
	require.Equal(t, "second-url", g.URL)
	require.NotEqual(t, "x", g.Title)

	s.APIRequest(t, "PATCH", "/api/gists/"+first, tok, `{"url": "taken-url"}`, 200)
	s.APIRequest(t, "PATCH", "/api/gists/"+first, tok, `{"url": "Taken-Url"}`, 200)

	s.Register(t, "other")
	otherTok := apiTokenFor(t, s, "other", db.ReadWritePermission)
	other := createGistViaAPI(t, s, otherTok, gistWithURL("other-url"))
	s.APIRequest(t, "PATCH", "/api/gists/"+other, otherTok, `{"url": "taken-url"}`, 200)
	g, err = db.GetGistByUUID(other)
	require.NoError(t, err)
	require.Equal(t, "taken-url", g.URL)
}

// TestUpdateGist_TopicsUpdateSearch - topics set or cleared through PATCH
// reach the search index.
func TestUpdateGist_TopicsUpdateSearch(t *testing.T) {
	s, tok := setupCreateGist(t)
	id := createSeedGist(t, s, tok)
	g, err := db.GetGistByUUID(id)
	require.NoError(t, err)

	// Indexing runs in the background: wait for the gist's creation to be
	// indexed, so that it can't overwrite the PATCH's entry.
	require.Eventually(t, func() bool { return anonymousIndexHasGist(g) }, 10*time.Second, 50*time.Millisecond)

	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"topics": ["searchable"]}`, 200)
	require.Eventually(t, func() bool { return indexHasTopic(g, "searchable") }, 10*time.Second, 50*time.Millisecond,
		"the index entry must carry the new topic")

	s.APIRequest(t, "PATCH", "/api/gists/"+id, tok, `{"topics": []}`, 200)
	require.Eventually(t, func() bool { return !indexHasTopic(g, "searchable") }, 10*time.Second, 50*time.Millisecond,
		"the index entry must lose the cleared topic")
}

// indexHasTopic reports whether an anonymous search of the index for topic
// returns g.
func indexHasTopic(g *db.Gist, topic string) bool {
	ids, _, _, err := index.SearchGists(index.SearchGistMetadata{Topic: topic}, 0, 1, 10)
	return err == nil && slices.Contains(ids, g.ID)
}
