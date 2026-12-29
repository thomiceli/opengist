package render

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/git"
	"github.com/thomiceli/opengist/internal/render/lang"
)

// The template prints the lines of a preview, unless its extension is .md.
func TestPreviewOfOtherMarkdownExtensions(t *testing.T) {
	for _, filename := range []string{"notes.markdown", "notes.mkd", "README.md~"} {
		t.Run(filename, func(t *testing.T) {
			preview, err := HighlightGistPreview(&db.Gist{PreviewFilename: filename, Preview: "# Title"})
			require.NoError(t, err)
			require.Empty(t, preview.HTML)
			require.Len(t, preview.Lines, 1)
			require.Contains(t, preview.Lines[0], "Title")
		})
	}
}

func TestUppercaseExtensions(t *testing.T) {
	tests := map[string]struct{ content, html, fileType string }{
		"README.MD": {"# Title", "<h1>Title</h1>", "Markdown"},
		"flow.MMD":  {"graph TD;", `class="mermaid"`, "Mermaid"},
	}

	for filename, test := range tests {
		t.Run(filename, func(t *testing.T) {
			file := &git.File{
				Filename: filename,
				Content:  test.content,
				MimeType: git.DetectMimeType([]byte(test.content), filepath.Ext(filename)),
			}
			rendered, ok := RenderFiles([]*git.File{file})[0].(HighlightedFile)
			require.True(t, ok)
			require.Equal(t, test.fileType, rendered.Type)
			require.Contains(t, rendered.HTML, test.html)

			preview, err := HighlightGistPreview(&db.Gist{PreviewFilename: filename, Preview: test.content})
			require.NoError(t, err)
			require.Contains(t, preview.HTML, test.html)
		})
	}

	require.Equal(t, "Markdown", lang.Parse(&git.File{
		Filename: "README.MD",
		MimeType: git.DetectMimeType([]byte("# Title"), ".MD"),
	}))

	table := &git.File{
		Filename: "DATA.CSV",
		Content:  "a,b\n1,2\n",
		MimeType: git.DetectMimeType([]byte("a,b\n1,2\n"), ".CSV"),
	}
	require.IsType(t, &CSVFile{}, RenderFiles([]*git.File{table})[0])
}

func TestLanguage(t *testing.T) {
	languages := map[string]string{
		"README.md":   "markdown",
		"README.MD":   "markdown",
		"notes.mkd":   "markdown",
		"main.go":     "Go",
		"MAIN.GO":     "Go",
		"notes.txt":   "Text",
		"NOTES.TXT":   "Text",
		"unknown.XYZ": "Text",
		"NOEXTENSION": "Text",
	}
	for filename, language := range languages {
		require.Equal(t, language, lang.Name(lang.Lexer(filename)), filename)
	}
}
