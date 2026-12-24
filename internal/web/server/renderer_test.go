package server

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/web/handlers"
)

func TestAddMetadataToSearchQuery(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"", "language:Go"},
		{"hello", "hello language:Go"},
		{"hello big world", "hello big world language:Go"},
		{"hello user:thomas world", "hello world language:Go user:thomas"},
		{"hello language:Python", "hello language:Go"},
		{"title:notes user:thomas", "language:Go title:notes user:thomas"},
		{"all:hello", "hello language:Go"},
	} {
		got := addMetadataToSearchQuery(tc.query, "language", "Go")
		require.Equal(t, tc.want, got)

		// The free text must survive being parsed again
		require.Equal(t, handlers.ParseSearchQueryStr(tc.want), handlers.ParseSearchQueryStr(got))
	}
}
