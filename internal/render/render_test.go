package render

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/git"
	"github.com/thomiceli/opengist/internal/render/lang"
)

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
}
