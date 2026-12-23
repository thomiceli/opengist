package render

import (
	"strconv"

	"github.com/rs/zerolog/log"
	"github.com/yuin/goldmark/ast"
	astex "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

type checkboxTransformer struct{}

func (t *checkboxTransformer) Transform(node *ast.Document, _ text.Reader, _ parser.Context) {
	i := 1
	err := ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if _, ok := n.(*astex.TaskCheckBox); ok {
				listitem := n.Parent().Parent()
				listitem.SetAttribute([]byte("data-checkbox-nb"), []byte(strconv.Itoa(i)))
				i += 1
			}
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		log.Err(err)
	}
}

// Checkbox toggles a checkbox of a Markdown file and leaves the rest of the file
// untouched. The file is parsed the same way as to display it, so that
// checkboxNb is the number checkboxTransformer gave to the checkbox.
func Checkbox(content string, checkboxNb int) (string, error) {
	source := []byte(content)
	document := newMarkdownWithSvgExtension().Parser().Parse(text.NewReader(source))

	i := 1
	err := ast.Walk(document, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if checkbox, ok := n.(*astex.TaskCheckBox); ok {
				if i == checkboxNb {
					mark := byte('x')
					if checkbox.IsChecked {
						mark = ' '
					}
					source[checkbox.Pos()+1] = mark // Pos is the opening bracket
					return ast.WalkStop, nil
				}
				i += 1
			}
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}

	return string(source), nil
}
