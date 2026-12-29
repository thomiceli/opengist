package render

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/yuin/goldmark/ast"
	astex "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// checkboxes returns the checkboxes of a document in the order of the page.
func checkboxes(document ast.Node) []*astex.TaskCheckBox {
	var found []*astex.TaskCheckBox
	_ = ast.Walk(document, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if checkbox, ok := n.(*astex.TaskCheckBox); ok && entering {
			found = append(found, checkbox)
		}
		return ast.WalkContinue, nil
	})
	return found
}

// checkboxTransformer numbers the checkboxes from 1, for the page to tell Checkbox
// which one was clicked.
type checkboxTransformer struct{}

func (t *checkboxTransformer) Transform(document *ast.Document, _ text.Reader, _ parser.Context) {
	for i, checkbox := range checkboxes(document) {
		listItem := checkbox.Parent().Parent()
		listItem.SetAttribute([]byte("data-checkbox-nb"), []byte(strconv.Itoa(i+1)))
	}
}

// Checkbox toggles a checkbox of a Markdown file and leaves the rest of the file
// untouched. The file is parsed the same way as to display it, for the checkboxes
// to have the same numbers.
func Checkbox(content string, checkboxNb int) (string, error) {
	source := []byte(content)
	found := checkboxes(newMarkdownWithSvgExtension().Parser().Parse(text.NewReader(source)))
	if checkboxNb < 1 || checkboxNb > len(found) {
		return "", fmt.Errorf("no checkbox %d in this file", checkboxNb)
	}

	checkbox := found[checkboxNb-1]
	mark := byte('x')
	if checkbox.IsChecked {
		mark = ' '
	}
	source[checkbox.Pos()+1] = mark // Pos is the opening bracket

	// "- [x]: word" is a link definition: keep the item with a space before the colon.
	end := checkbox.Pos() + 3
	if mark == 'x' && end < len(source) && source[end] == ':' {
		source = slices.Insert(source, end, ' ')
	}
	return string(source), nil
}
