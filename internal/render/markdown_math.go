package render

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	astex "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// GitHub-style math: $...$ or $`...`$ in a line of text, $$...$$ on its own.
// See https://docs.github.com/en/get-started/writing-on-github/working-with-advanced-formatting/writing-mathematical-expressions
//
// The formula is kept as it is written, out of reach of the rest of Markdown, in
// a <span class="math"> that public/ts/math.ts draws in the browser. Where no
// script runs, as in embeds, its source is shown. ```math blocks need nothing
// here, math.ts finds them by their language.
//
// What surrounds a dollar sign tells formulas from prices, shell variables and
// the like. The rules are close to GitHub's, but a $$ block can follow a line of
// text, a formula can follow a [ or a *, and it can't be ordinary words, or end with
// a space or where a variable or another price starts.

// -- Math extension -- //

type mathExtension struct{}

func (e *mathExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(&mathParser{}, 50),
	))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&mathRenderer{}, 50),
	))
}

// -- Math node -- //

// mathNode holds the lines of a formula, delimiters included, as its children.
// goldmark also looks there for the alt text of an image.
type mathNode struct {
	ast.BaseInline
	inTableCell bool
}

var mathNodeKind = ast.NewNodeKind("Math")

func (n *mathNode) Kind() ast.NodeKind { return mathNodeKind }

func (n *mathNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

// -- Math parser -- //

type mathParser struct{}

// mathUnclosed remembers the last block where a $` is never closed. A file full of
// them would otherwise be searched to the end of the block for each one.
var mathUnclosed = parser.NewContextKey()

func (p *mathParser) Trigger() []byte { return []byte{'$'} }

func (p *mathParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, _ := block.PeekLine()
	closing := "$"
	if bytes.HasPrefix(line, []byte("$`")) {
		closing = "`$"
	} else if bytes.HasPrefix(line, []byte("$$")) {
		closing = "$$"
	}

	// every opening delimiter is as long as its closing one
	from := len(closing)
	spaced := from == len(line) || util.IsSpace(line[from])
	// don't use block.LineOffset, it reads the line again on each call
	n, position := block.Position()
	startsLine := position.Start == parent.Lines().At(n).Start
	switch {
	case bytes.HasPrefix(line, []byte("$$$")), closing == "$$" && markupEnd.Match(line[from:]):
		return nil // a price rating
	case closing == "`$":
		if pc.Get(mathUnclosed) == parent {
			return nil
		}
	case !startsLine && !opensMath(parent, block, line[from:]):
		return nil
	case spaced && (closing == "$" || !startsLine):
		return nil // only the $$ of a block can have a space after it
	}

	node := &mathNode{inTableCell: parent.Kind() == astex.KindTableCell}
	for {
		line, segment := block.PeekLine()
		if line == nil {
			if closing == "`$" {
				pc.Set(mathUnclosed, parent)
			}
			return nil
		}
		for i := from; i < len(line); i++ {
			switch {
			case bytes.HasPrefix(line[i:], []byte(closing)):
				end := i + len(closing)
				empty := i == from && from > 0
				formula := block.Source()[position.Start+len(closing) : segment.Start+i]
				if empty || closing != "`$" && isText(formula) || !closesMath(closing, line[:i], line[end:], spaced) {
					return nil
				}
				node.AppendChild(node, ast.NewRawTextSegment(segment.WithStop(segment.Start+end)))
				block.Advance(end)
				return node
			case line[i] == '`' && closing != "`$":
				return nil // a code span, which comes first
			case line[i] == '\\':
				i++
			}
		}
		node.AppendChild(node, ast.NewRawTextSegment(segment))
		block.AdvanceLine()
		from = 0
	}
}

// Prices can be in bold, in a link or in parentheses: **$** or **$$**, [$5](a) or
// [$/month](b). There, a dollar sign at the end doesn't open a formula, and one at
// the start doesn't close it.
var (
	markupEnd = regexp.MustCompile(`^([*_\])"”.,;:!?]|~~)+[\s/()<]`)
	// but not the star of \Sigma^ *
	markupStart = regexp.MustCompile(`(^|[^^]\s)([*_\[("“]|~~)+$`)
	// what is between the dollar signs of $-$$ or $5/$$
	priceRange = regexp.MustCompile(`^[^\pL\\]*$`)
	// two words in a row, but not AB, CD
	words = regexp.MustCompile(`\pL{2}[)\]"'”’.,;:!?*~]*\s+[(\["'“‘*~]*\pL[\p{Ll}\p{Lo}]`)
)

// opensMath reports whether a formula can start inside a line, before after, the
// rest of it: behind a space, an opening parenthesis or something else than text,
// like **.
func opensMath(parent ast.Node, block text.Reader, after []byte) bool {
	before := block.PrecendingCharacter()
	if unicode.IsSpace(before) {
		return true
	}
	_, afterText := parent.LastChild().(*ast.Text)
	return (!afterText || before == '(') && !markupEnd.Match(after)
}

// isText reports whether a formula would be the text between two prices, as in $5 for
// lunch and 10$, **8 $** and 5$ or <b>$5</b> and <b>$</b>.
func isText(formula []byte) bool {
	isLaTeX := bytes.ContainsAny(formula, `\^_=`)
	return bytes.Contains(formula, []byte("</")) || !isLaTeX && (markupEnd.Match(formula) || words.Match(formula))
}

// closesMath reports whether a formula can end between before and after, the rest
// of its line. A $$ block, with a space after its opening $$, also ends its line.
func closesMath(delimiter string, before, after []byte, isBlock bool) bool {
	next := byte(' ')
	if len(after) > 0 {
		next = after[0]
	}
	if delimiter != "`$" && (markupStart.Match(before) || next == '$' && priceRange.Match(before)) {
		return false // the start of another price
	}
	switch delimiter {
	case "$":
		// not the start of another variable: $HOME, $1, $_, ${HOME} or $(pwd)
		return len(before) > 0 && !util.IsSpace(before[len(before)-1]) &&
			!util.IsAlphaNumeric(next) && !strings.ContainsRune("_{(", rune(next))
	case "$$":
		return !util.IsAlphaNumeric(next) && next != '_' && (!isBlock || util.IsBlank(after))
	}
	return true
}

// -- Math renderer -- //

type mathRenderer struct{}

func (r *mathRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(mathNodeKind, r.render)
}

func (r *mathRenderer) render(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		_, _ = w.WriteString("</span>")
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString(`<span class="math">`)
	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		line := child.(*ast.Text).Value(source)
		if node.(*mathNode).inTableCell {
			// pipes are escaped there, but LaTeX reads \| as a double bar
			line = bytes.ReplaceAll(line, []byte(`\|`), []byte("|"))
		}
		_, _ = w.Write(util.EscapeHTML(line))
	}
	return ast.WalkSkipChildren, nil
}
