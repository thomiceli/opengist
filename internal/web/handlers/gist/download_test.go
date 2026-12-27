package gist_test

import (
	"archive/zip"
	"bytes"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	webtest "github.com/thomiceli/opengist/internal/web/test"
)

func TestDownloadZip(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	t.Run("MultipleFiles", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		resp := s.Request(t, "GET", "/"+username+"/"+identifier+"/archive/HEAD", nil, 200)

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		zipReader, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		require.NoError(t, err)
		require.Len(t, zipReader.File, 2)

		fileNames := make([]string, len(zipReader.File))
		contents := make([]string, len(zipReader.File))
		for i, file := range zipReader.File {
			fileNames[i] = file.Name
			f, err := file.Open()
			require.NoError(t, err)
			content, err := io.ReadAll(f)
			require.NoError(t, err)
			contents[i] = string(content)
			f.Close()
		}
		require.ElementsMatch(t, []string{"file.txt", "otherfile.txt"}, fileNames)
		require.ElementsMatch(t, []string{"hello world", "other content"}, contents)
	})

	t.Run("PrivateGist", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "2")

		s.Request(t, "GET", "/"+username+"/"+identifier+"/archive/HEAD", nil, 404)
	})

	t.Run("NonExistentRevision", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		// TODO: return 404
		s.Request(t, "GET", "/"+username+"/"+identifier+"/archive/zz", nil, 0)
	})
}

func TestRawFile(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	t.Run("ExistingFile", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		resp := s.Request(t, "GET", "/"+username+"/"+identifier+"/raw/HEAD/file.txt", nil, 200)

		require.Equal(t, `inline; filename=file.txt`, resp.Header.Get("Content-Disposition"))
		require.Equal(t, "11", resp.Header.Get("Content-Length"))
		require.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
		require.Contains(t, resp.Header.Get("Content-Type"), "text/plain")

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "hello world", string(body))
	})

	t.Run("NonExistentFile", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		s.Request(t, "GET", "/"+username+"/"+identifier+"/raw/HEAD/nonexistent.txt", nil, 404)
	})

	t.Run("NonExistentRevision", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		s.Request(t, "GET", "/"+username+"/"+identifier+"/raw/zz/file.txt", nil, 404)
	})

	t.Run("PrivateGist", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "2")

		s.Request(t, "GET", "/"+username+"/"+identifier+"/raw/HEAD/file.txt", nil, 404)
	})
}

func TestContentDispositionFilename(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	s.Register(t, "thomas")
	s.Login(t, "thomas")
	resp := s.Request(t, "POST", "/", url.Values{
		"title":   {"Test"},
		"name":    {"my file.txt", "отчет.txt", `a"b.txt`, "report (1).txt"},
		"content": {"a", "b", "c", "d"},
		"private": {"0"},
	}, 302)
	parts := strings.Split(strings.TrimPrefix(resp.Header.Get("Location"), "/"), "/")
	require.Len(t, parts, 2)
	gist, err := db.GetGist(parts[0], parts[1])
	require.NoError(t, err)
	commits, err := gist.Log("HEAD", 0, 1)
	require.NoError(t, err)
	s.Logout()

	base := "/" + parts[0] + "/" + parts[1]
	apiBase := "/api/gists/" + gist.Uuid + "/files/" + commits[0].Hash + "/"

	for _, c := range []struct{ path, params string }{
		{"my%20file.txt", `filename="my file.txt"`},
		{"%D0%BE%D1%82%D1%87%D0%B5%D1%82.txt", `filename*=utf-8''%D0%BE%D1%82%D1%87%D0%B5%D1%82.txt`},
		{"a%22b.txt", `filename="a\"b.txt"`},
		// Unescaped parentheses make the router hand over an encoded param.
		{"report%20(1).txt", `filename="report (1).txt"`},
	} {
		resp := s.Request(t, "GET", base+"/raw/HEAD/"+c.path, nil, 200)
		require.Equal(t, "inline; "+c.params, resp.Header.Get("Content-Disposition"))

		resp = s.Request(t, "GET", base+"/download/HEAD/"+c.path, nil, 200)
		require.Equal(t, "attachment; "+c.params, resp.Header.Get("Content-Disposition"))

		w, _ := s.APIRequest(t, "GET", apiBase+c.path, "", nil, 200)
		require.Equal(t, "inline; "+c.params, w.Header().Get("Content-Disposition"))
	}
}

func TestDownloadFile(t *testing.T) {
	s := webtest.Setup(t)
	defer webtest.Teardown(t)

	t.Run("ExistingFile", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		resp := s.Request(t, "GET", "/"+username+"/"+identifier+"/download/HEAD/file.txt", nil, 200)

		require.Equal(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
		require.Equal(t, `attachment; filename=file.txt`, resp.Header.Get("Content-Disposition"))
		require.Equal(t, "11", resp.Header.Get("Content-Length"))
		require.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
		require.Empty(t, resp.Header.Get("Cross-Origin-Resource-Policy"))

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "hello world", string(body))
	})

	t.Run("NonExistentFile", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		resp := s.Request(t, "GET", "/"+username+"/"+identifier+"/download/HEAD/nonexistent.txt", nil, 404)

		_, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		// TODO: change the response to not found
		// require.Equal(t, "File not found", string(body))
	})

	t.Run("NonExistentRevision", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "0")

		resp := s.Request(t, "GET", "/"+username+"/"+identifier+"/download/zz/file.txt", nil, 404)

		_, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		// TODO: change the response to not found
		// require.Equal(t, "File not found", string(body))
	})

	t.Run("PrivateGist", func(t *testing.T) {
		_, _, username, identifier := s.CreateGist(t, "2")

		s.Request(t, "GET", "/"+username+"/"+identifier+"/download/HEAD/file.txt", nil, 404)

		s.Login(t, "thomas")
		resp := s.Request(t, "GET", "/"+username+"/"+identifier+"/download/HEAD/file.txt", nil, 200)
		require.Equal(t, "same-origin", resp.Header.Get("Cross-Origin-Resource-Policy"))
		s.Logout()
	})
}
