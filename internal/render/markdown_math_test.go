package render

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/git"
)

var mathSpan = regexp.MustCompile(`(?s)<span class="math">(.*?)</span>`)

func TestMarkdownMath(t *testing.T) {
	tests := map[string]struct {
		source   string
		formulas []string
	}{
		"Inline":              {"So $E = mc^2$ here.", []string{"$E = mc^2$"}},
		"MarkdownCharacters":  {"Both $a_1 b_1$ and $c^* + d^*$.", []string{"$a_1 b_1$", "$c^* + d^*$"}},
		"HTMLCharacters":      {"If $a < b$ & $x > y$.", []string{"$a < b$", "$x > y$"}},
		"Backslashes":         {`A set $\{a\}$.`, []string{`$\{a\}$`}},
		"Backticks":           {"So $`a_1 * b_1`$ here.", []string{"$`a_1 * b_1`$"}},
		"EscapedDollar":       {`So $\sqrt{\$4}$ here.`, []string{`$\sqrt{\$4}$`}},
		"EscapedInBackticks":  {"So $`\\sqrt{\\$4}`$ here.", []string{"$`\\sqrt{\\$4}`$"}},
		"TwoLines":            {"So $a\n= b$ here.", []string{"$a\n= b$"}},
		"Punctuation":         {"($x$), $y$; $z$-axis.", []string{"$x$", "$y$", "$z$"}},
		"InHeading":           {"# Euler $x$", []string{"$x$"}},
		"InBold":              {"**$x$** and **a**$y$", []string{"$x$", "$y$"}},
		"ScriptAfterBold":     {"**CO**$_2$ and *C*$^*$.", []string{"$_2$", "$^*$"}},
		"InTable":             {"| a |\n|---|\n| $x$ |", []string{"$x$"}},
		"PipeInTable":         {"| a |\n|---|\n| $P(A\\|B)$ |", []string{"$P(A|B)$"}},
		"Brackets":            {"Both ($]0, 1]$) and [$[0, 1[$].", []string{"$]0, 1]$", "$[0, 1[$"}},
		"Stars":               {"With $* : G \\to G$, **$*$** and $\\Sigma^ *$.", []string{"$* : G \\to G$", "$*$", "$\\Sigma^ *$"}},
		"StarInBackticks":     {"So $`A *`$ here.", []string{"$`A *`$"}},
		"SideBySide":          {`So $-$ or $x$$\{1\}$$y$.`, []string{"$-$", "$x$", `$\{1\}$`, "$y$"}},
		"DoubleBar":           {`The norm $\|x\|$.`, []string{`$\|x\|$`}},
		"InTask":              {"- [ ] do $x$", []string{"$x$"}},
		"InImage":             {"![Plot of $x^2$](plot.png) and $y$", []string{"$y$"}},
		"DoubleDollarsInText": {"So $$x^2$$ here.", []string{"$$x^2$$"}},
		"Block":               {"$$\na \\\\\nb * c * d\n$$", []string{"$$\na \\\\\nb * c * d\n$$"}},
		"BlockOnOneLine":      {"$$ x^2 $$", []string{"$$ x^2 $$"}},
		"BlockWindowsNewline": {"$$\r\nx\r\n$$\r\n", []string{"$$\r\nx\r\n$$"}},
		"BlockBetweenText":    {"With:\n$$\nx\n$$\nwhere", []string{"$$\nx\n$$"}},
		"BlockInList":         {"- With:\n  $$\n  x\n  $$", []string{"$$\nx\n$$"}},
		"BlockInQuote":        {"> With:\n> $$\n> x\n> $$", []string{"$$\nx\n$$"}},
		"BlockInAlert":        {"> [!NOTE]\n> $$\n> x\n> $$", []string{"$$\nx\n$$"}},
		"QuoteWithoutSpace":   {"> a\n>$x$", []string{"$x$"}},
		"Words":               {`With $AB, CD$, $P(A and B)$, $total cost = 5$, $\mathrm{to be}$ and $` + "`to be`$.", []string{"$AB, CD$", "$P(A and B)$", "$total cost = 5$", `$\mathrm{to be}$`, "$`to be`$"}},

		"Prices":              {"It costs $5 today and $10 tomorrow.", nil},
		"PriceRange":          {"Either $5-$10, $5/$10 or US$5 to US$10.", nil},
		"PriceRatings":        {"From $ cheap, $$ fair and $$$ expensive to $$$$ luxury.", nil},
		"PriceRatingsOnly":    {"$$$ to $$$\n\nJoe's ($$$), Taco ($$)", nil},
		"PriceRatingRanges":   {"From $-$$ to $$–$$$ or **$**/**$$**.", nil},
		"PricesInBold":        {"**$** under 10$, **$$** fair and **$$$** expensive", nil},
		"PricesInEmphasis":    {"_$_ under 10$, then $5 and _$/month_.", nil},
		"PricesInDeletions":   {"Was ~~$~~ 10$, then $5 and ~~$/month~~.", nil},
		"PricesInParentheses": {"Joe's ($), 10$, Taco ($$) and Chez Anne ($$$), $5 ($/day)", nil},
		"PricesInLinks":       {"[$](a) under 10$, [$5/month](b) or [$/year](c)", nil},
		"PricesInHTML":        {"<b>$</b> under 10$, <b>$$</b> or <b>$$$</b>", nil},
		"PriceOnNextLine":     {"It costs $5 or\n**$** more.", nil},
		"RatingsInText":       {"Joe's (Italian, $$), **Taco** (Mexican, $$) and **Anne's $$** or Bob's $$", nil},
		"RatingsInLinks":      {"[Joe's $$](a?b=c) or [Taco $$](d)", nil},
		"RatingsInLegend":     {"$: cheap, $$: fair; Joe's $$, Taco $$. Anne $$!", nil},
		"RatingsOnTheirLine":  {"Joe's\n$$\nGood pizza\nTaco\n$$", nil},
		"RatingStartingLine":  {"$$ cheap, $$$ pricey", nil},
		"RatingEndingLine":    {"From $$ to $$", nil},
		"PricesInQuotes":      {"It costs $5, so “$” or \"$\" for “Joe's $$”, “Taco $$”.", nil},
		"WordsBetweenPrices":  {"Pay $5 (lunch), **dinner** 10$ extra.", nil},
		"PricesAfterNumbers":  {"Pay **10 $**, 5$ or (8 $) 7$.", nil},
		"PricesInTags":        {"Pay <b>$5_000</b>, <b>$</b> or <i>$6</i>/<i>$</i>.", nil},
		"DollarStartingLine":  {"a $b\n$ c", nil},
		"QuotedPrices":        {`Write "$49", "30 USD", "$/month".`, nil},
		"EscapedPrices":       {`Either \$5 or \$10.`, nil},
		"Variables":           {"Set $HOME and $PATH, or $1 and $_.", nil},
		"VariableAfterDollar": {"Either $a$_b, $$x$$_y or $$x$$y.", nil},
		"ShellPrompt":         {"$ ls and foo$", nil},
		"VariablesWithBraces": {"In ${HOME}/${USER} or $HOME/${USER}.", nil},
		"VariableInPath":      {"PATH=$HOME/bin:$PATH", nil},
		"Subshells":           {"In $(pwd)/$(id -u).", nil},
		"JQuery":              {"$('#a').after($('#b'))", nil},
		"Regexes":             {"Either ^a$ or ^b$.", nil},
		"PID":                 {"Use $$ for the PID, or $$ again.", nil},
		"PIDStartingLine":     {"$$ is the PID, and $$ again.", nil},
		"CodeSpans":           {"Run `echo $HOME and $PATH` now.", nil},
		"CodeSpanAfterPrice":  {"It costs $5, matched by `^\\d+$`.", nil},
		"CodeBlock":           {"```\n$x$\n```", nil},
		"Unclosed":            {"Only $$x here, and $y or $`z there.", nil},
		"Empty":               {"Nothing in $$$$ or $``$.", nil},
		"BlankLine":           {"$$\nx\n\ny\n$$", nil},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			output, err := MarkdownString(test.source)
			require.NoError(t, err)

			var formulas []string
			for _, match := range mathSpan.FindAllStringSubmatch(output, -1) {
				formulas = append(formulas, html.UnescapeString(match[1]))
			}
			require.Equal(t, test.formulas, formulas, output)
			require.Equal(t, strings.Count(test.source, "$"), strings.Count(output, "$"), output)
		})
	}
}

func TestMarkdownMathRenderers(t *testing.T) {
	source := "> [!NOTE]\n> $x < y$ is <b>small</b>"
	renderers := map[string]func(string) (string, error){
		"string": MarkdownString,
		"preview": func(source string) (string, error) {
			result, err := MarkdownGistPreview(&db.Gist{Preview: source})
			return result.HTML, err
		},
		"file": func(source string) (string, error) {
			result, err := renderMarkdownFile(&git.File{Content: source})
			return result.HTML, err
		},
		"comment": func(source string) (string, error) {
			return RenderComments([]*db.GistComment{{Content: source}})[0].HTML, nil
		},
	}

	for name, render := range renderers {
		t.Run(name, func(t *testing.T) {
			output, err := render(source)
			require.NoError(t, err)
			require.Contains(t, output, `<span class="math">$x &lt; y$</span>`)
			require.Contains(t, output, `markdown-alert-note`)
		})
	}
}

func TestMarkdownMathInAltText(t *testing.T) {
	output, err := MarkdownString("![Plot of $x_1 < y_1$ and $\\{z\\}$](plot.png)")
	require.NoError(t, err)
	require.Contains(t, output, `alt="Plot of $x_1 &lt; y_1$ and $\{z\}$"`)
}

// public/ts/math.ts finds these blocks by their class.
func TestMarkdownMathCodeBlock(t *testing.T) {
	output, err := MarkdownString("```math\n\\sqrt{x}\n```")
	require.NoError(t, err)
	require.Contains(t, output, "<code class=\"language-math\">\\sqrt{x}\n</code>")
}
