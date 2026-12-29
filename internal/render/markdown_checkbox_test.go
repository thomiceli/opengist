package render

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckbox(t *testing.T) {
	// Written in ways that a Markdown formatter would change. The page shows the
	// SVG as an image.
	source := "Title\n=====\n\n" +
		"__bold__ and $\\mathbf{x}_{i} + \\mathbf{y}_{j}$\n\n" +
		"<svg width=\"10\"><g>\n- [ ] not a task\n</g></svg>\n\n" +
		"* [ ] first\n    * [x] second\n\n" +
		"```\n- [ ] not a task\n```\n\n" +
		"1) [X] third\n\n2) [ ] fourth\n"

	tests := []struct {
		name       string
		checkboxNb int
		old, new   string
	}{
		{"check", 1, "[ ] first", "[x] first"},
		{"uncheck nested", 2, "[x] second", "[ ] second"},
		{"uncheck uppercase", 3, "[X] third", "[ ] third"},
		{"check in loose list", 4, "[ ] fourth", "[x] fourth"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Contains(t, source, tt.old)
			result, err := Checkbox(source, tt.checkboxNb)
			require.NoError(t, err)
			require.Equal(t, strings.Replace(source, tt.old, tt.new, 1), result)
		})
	}

	// "[x]: word" would be a link definition, and the item would be gone.
	result, err := Checkbox("- [ ]: later\n- [ ] two\n", 1)
	require.NoError(t, err)
	require.Equal(t, "- [x] : later\n- [ ] two\n", result)

	for _, checkboxNb := range []int{-1, 0, 5} {
		_, err := Checkbox(source, checkboxNb)
		require.Error(t, err, checkboxNb)
	}
}
