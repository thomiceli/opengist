package render

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/db"
)

func TestMarkdownMath(t *testing.T) {
	tests := []struct {
		name, source, want string
	}{
		{"inline", `Here $e^{i\pi} + 1 = 0$.`, `<p>Here <span class="math">$e^{i\pi} + 1 = 0$</span>.</p>`},
		{"inline next to punctuation", `($x$), $y$-axis`, `<p>(<span class="math">$x$</span>), <span class="math">$y$</span>-axis</p>`},
		{"inline without spaces around", `其中$x$是变量`, `<p>其中<span class="math">$x$</span>是变量</p>`},
		{"inline is not Markdown", `$a*b*c$ and $\{x_1\}_{i}$`, `<p><span class="math">$a*b*c$</span> and <span class="math">$\{x_1\}_{i}$</span></p>`},
		{"inline with an escaped dollar", `$a\$b$`, `<p><span class="math">$a\$b$</span></p>`},
		{"inline in a table", "| a |\n|---|\n| $P(A\\|B)$ |", "<table>\n<thead>\n<tr>\n<th>a</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td><span class=\"math\">$P(A|B)$</span></td>\n</tr>\n</tbody>\n</table>"},
		{"display in a paragraph", `so $$x^2$$ is`, `<p>so <span class="math">$$x^2$$</span> is</p>`},

		{"block", "$$\nx\n=\ny\n- z\n$$", "<p class=\"math\">$$\nx\n=\ny\n- z\n$$</p>"},
		{"block on one line", "$$ x $$\n\nend", "<p class=\"math\">$$ x $$</p>\n<p>end</p>"},
		{"block between text", "one\n$$\nx\n$$  \ntwo", "<p>one</p>\n<p class=\"math\">$$\nx\n$$</p>\n<p>two</p>"},
		{"block in a blockquote", "> $$\n> x\n> $$", "<blockquote>\n<p class=\"math\">$$\nx\n$$</p>\n</blockquote>"},
		{"block in a list", "- a\n\n  $$\n  x\n  $$", "<ul>\n<li>\n<p>a</p>\n<p class=\"math\">$$\nx\n$$</p>\n</li>\n</ul>"},

		{"prices", `from $5 to $10`, `<p>from $5 to $10</p>`},
		{"variables", `$PATH:$HOME/bin, $A-$B and ${C}`, `<p>$PATH:$HOME/bin, $A-$B and ${C}</p>`},
		{"spaces inside", `a $ x$ or $x $ or $$ x $$ b`, `<p>a $ x$ or $x $ or $$ x $$ b</p>`},
		{"letters and digits outside", `a$x$ $x$b $x$2`, `<p>a$x$ $x$b $x$2</p>`},
		{"escaped", `\$x$ and $x\$`, `<p>$x$ and $x$</p>`},
		{"code spans", "`$x$` and $a `b$`", `<p><code>$x$</code> and $a <code>b$</code></p>`},
		{"on two lines", "$a\nb$", "<p>$a\nb$</p>"},
		{"empty", "$$\n$$\n\n$$$$", "<p>$$\n$$</p>\n<p>$$$$</p>"},
		{"block not closed", "$$ is the process ID\n\n# Title", "<p>$$ is the process ID</p>\n<h1>Title</h1>"},
		{"block with a blank line", "$$\na\n\nb\n$$", "<p>$$\na</p>\n<p>b\n$$</p>"},
		{"block longer than its blockquote", "> $$ *a*\nb $$", "<blockquote>\n<p>$$ <em>a</em>\n</p>\n</blockquote>\n<p>b $$</p>"},

		{"inline HTML", `$</span><img src=x onerror="alert(1)">$`, `<p><span class="math">$&lt;/span&gt;&lt;img src=x onerror=&quot;alert(1)&quot;&gt;$</span></p>`},
		{"block HTML", "$$\n</p><script>alert(1)</script>\n$$", "<p class=\"math\">$$\n&lt;/p&gt;&lt;script&gt;alert(1)&lt;/script&gt;\n$$</p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := MarkdownString(tt.source)
			require.NoError(t, err)
			require.Equal(t, tt.want+"\n", output)
		})
	}
}

// List previews stop after a few lines, which can leave a block without its end.
func TestMarkdownMathPreview(t *testing.T) {
	preview, err := MarkdownGistPreview(&db.Gist{Preview: "$x$\n\n$$\ny\n+ z"})
	require.NoError(t, err)
	require.Equal(t, "<p><span class=\"math\">$x$</span></p>\n<p>$$\ny</p>\n<ul>\n<li>z</li>\n</ul>\n", preview.HTML)
}
