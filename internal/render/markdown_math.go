package render

import (
	"bytes"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	astex "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// LaTeX math in Markdown, inline between $ or on its own between $$, e.g.
//
//	Euler's identity is $e^{i\pi} + 1 = 0$.
//
//	$$
//	\int_0^1 x^2 \, dx = \frac{1}{3}
//	$$
//
// Only the math is found here: its source is written as is, dollar signs
// included, in an element with the class "math" that public/ts/math.ts renders
// in the browser. Without that script, as in embeds, the source is displayed.

// -- Math extension -- //

type mathExtension struct{}

func (e *mathExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(util.Prioritized(&mathBlockParser{}, 700)),
		parser.WithInlineParsers(util.Prioritized(&mathInlineParser{}, 100)),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&mathRenderer{}, 100),
	))
}

// indexDollars returns the index of the first dollars ("$" or "$$") in source
// that is not escaped by a backslash, or -1.
func indexDollars(source []byte, dollars string) int {
	for i := 0; i < len(source); i++ {
		if source[i] == '\\' {
			i++
		} else if bytes.HasPrefix(source[i:], []byte(dollars)) {
			return i
		}
	}
	return -1
}

// -- Math nodes -- //

type mathInline struct {
	ast.BaseInline
}

var mathInlineKind = ast.NewNodeKind("MathInline")

func (n *mathInline) Kind() ast.NodeKind { return mathInlineKind }

func (n *mathInline) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

type mathBlock struct {
	ast.BaseBlock
	stop int // where the closing $$ ends in the source
}

var mathBlockKind = ast.NewNodeKind("MathBlock")

func (n *mathBlock) Kind() ast.NodeKind { return mathBlockKind }

func (n *mathBlock) IsRaw() bool { return true }

func (n *mathBlock) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

// -- Math inline parser -- //

type mathInlineParser struct{}

func (p *mathInlineParser) Trigger() []byte { return []byte{'$'} }

// Parse applies the rules of GitHub, which keep prices ($5 and $10) and
// variables ($PATH:$HOME) as text: the next dollar sign on the line has to close
// the math, there is no space just inside the dollar signs, and no letter or
// digit just outside. As code spans take precedence, there is no backtick either.
func (p *mathInlineParser) Parse(parent ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, segment := block.PeekLine()
	dollars := "$"
	if bytes.HasPrefix(line, []byte("$$")) {
		dollars = "$$"
	}

	length := indexDollars(line[len(dollars):], dollars)
	if length < 1 {
		return nil
	}
	math := line[len(dollars) : len(dollars)+length]
	stop := length + 2*len(dollars)

	if util.IsSpace(math[0]) || util.IsSpace(math[length-1]) || bytes.IndexByte(math, '`') >= 0 ||
		touchesMath(block.PrecendingCharacter()) || stop < len(line) && touchesMath(rune(line[stop])) {
		return nil
	}

	node := &mathInline{}
	source := segment.WithStop(segment.Start + stop)
	if parent.Kind() == astex.KindTableCell {
		// Pipes are escaped in table cells, but LaTeX reads \| as a norm.
		for {
			i := bytes.Index(source.Value(block.Source()), []byte(`\|`))
			if i < 0 {
				break
			}
			node.AppendChild(node, ast.NewRawTextSegment(source.WithStop(source.Start+i)))
			source = source.WithStart(source.Start + i + 1)
		}
	}
	node.AppendChild(node, ast.NewRawTextSegment(source))

	block.Advance(stop)
	return node
}

// touchesMath reports whether a dollar sign next to r can't delimit math. Only
// ASCII letters count, since languages like Chinese don't put spaces around math.
func touchesMath(r rune) bool {
	return r == '$' || r < utf8.RuneSelf && util.IsAlphaNumeric(byte(r))
}

// -- Math block parser -- //

type mathBlockParser struct{}

func (p *mathBlockParser) Trigger() []byte { return []byte{'$'} }

func (p *mathBlockParser) Open(_ ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	_, segment := reader.PeekLine()
	start := segment.Start - segment.Padding + pc.BlockOffset()
	length := mathBlockLength(reader.Source()[start:])
	if length == 0 {
		return nil, parser.NoChildren
	}

	node := &mathBlock{stop: start + length}
	node.Lines().Append(text.NewSegment(start, min(segment.Stop, node.stop)))
	return node, parser.NoChildren
}

// mathBlockLength returns the length of the math block that source starts with,
// or 0 if there is none. The next $$ has to close the block, at the end of a line
// and before any blank line. Otherwise a lone $$, which is also the process ID in
// a shell, would turn the rest of the document into math.
func mathBlockLength(source []byte) int {
	const dollars = "$$"
	if !bytes.HasPrefix(source, []byte(dollars)) {
		return 0
	}

	for start := len(dollars); start < len(source); {
		line := source[start:]
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line = line[:i+1]
		}
		if i := indexDollars(line, dollars); i >= 0 {
			stop := start + i + len(dollars)
			if util.IsBlank(source[len(dollars):start+i]) || !util.IsBlank(line[i+len(dollars):]) {
				return 0
			}
			return stop
		}
		if start > len(dollars) && util.IsBlank(line) {
			return 0
		}
		start += len(line)
	}
	return 0
}

func (p *mathBlockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	n := node.(*mathBlock)
	line, segment := reader.PeekLine()
	if segment.Start >= n.stop || util.IsBlank(line) {
		return parser.Close
	}

	n.Lines().Append(segment.WithStop(min(segment.Stop, n.stop)))
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

// Close makes a paragraph of a block whose container, a blockquote or a list
// item, ended before the closing $$. Open doesn't look for containers.
func (p *mathBlockParser) Close(node ast.Node, _ text.Reader, _ parser.Context) {
	n := node.(*mathBlock)
	if n.Lines().At(n.Lines().Len()-1).Stop == n.stop {
		return
	}

	paragraph := ast.NewParagraph()
	paragraph.SetLines(n.Lines())
	n.Parent().ReplaceChild(n.Parent(), n, paragraph)
}

func (p *mathBlockParser) CanInterruptParagraph() bool { return true }

func (p *mathBlockParser) CanAcceptIndentedLine() bool { return false }

// -- Math renderer -- //

type mathRenderer struct{}

func (r *mathRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(mathInlineKind, r.renderInline)
	reg.Register(mathBlockKind, r.renderBlock)
}

func (r *mathRenderer) renderInline(w util.BufWriter, _ []byte, _ ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString(`<span class="math">`)
	} else {
		_, _ = w.WriteString("</span>")
	}
	return ast.WalkContinue, nil
}

func (r *mathRenderer) renderBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString(`<p class="math">`)
		for i := range node.Lines().Len() {
			line := node.Lines().At(i)
			html.DefaultWriter.RawWrite(w, line.Value(source))
		}
		_, _ = w.WriteString("</p>\n")
	}
	return ast.WalkContinue, nil
}
