// Package lang tells what a gist file is from its name: how it is rendered, and
// its language. Kept dependency-light (no db import) so callers in lower layers
// (db, API types) can use it without creating import cycles.
package lang

import (
	"path/filepath"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/thomiceli/opengist/internal/git"
)

// IsMarkdown reports whether a file is rendered as Markdown. Code and templates
// all have to ask here: when two of them disagree, the file shows up empty.
func IsMarkdown(filename string) bool {
	return strings.EqualFold(filepath.Ext(filename), ".md")
}

// IsMermaid reports whether a file is rendered as a Mermaid diagram.
func IsMermaid(filename string) bool {
	return strings.EqualFold(filepath.Ext(filename), ".mmd")
}

// Parse returns the language label for a file (e.g. "Go", "Markdown", "SVG",
// "Text"). Falls back to "Text" for unknown / fallback lexers.
func Parse(file *git.File) string {
	mt := file.MimeType
	switch {
	case mt.IsCSV():
		return "CSV"
	case mt.IsText() && IsMarkdown(file.Filename):
		return "Markdown"
	case mt.IsSVG():
		return "SVG"
	case mt.CanBeEmbedded():
		return mt.RenderType()
	case mt.CanBeRendered():
		return Name(Lexer(file.Filename))
	default:
		return mt.RenderType()
	}
}

// Name returns the language of a lexer, "Text" for the fallback one.
func Name(lexer chroma.Lexer) string {
	name := lexer.Config().Name
	if name == "fallback" || name == "plaintext" {
		return "Text"
	}
	return name
}

// Lexer returns the lexer for a file name, or the fallback one.
func Lexer(filename string) chroma.Lexer {
	if lexer := lexers.Get(filename); lexer != nil {
		return lexer
	}
	return lexers.Fallback
}
