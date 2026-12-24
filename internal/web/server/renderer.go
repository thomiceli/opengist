package server

import (
	gojson "encoding/json"
	"errors"
	"fmt"
	htmlpkg "html"
	"html/template"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog/log"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/index"
	"github.com/thomiceli/opengist/internal/web/context"
	"github.com/thomiceli/opengist/internal/web/handlers"
	"github.com/thomiceli/opengist/public"
	"github.com/thomiceli/opengist/templates"
)

type Template struct {
	templates *template.Template
	// pages holds layout-based templates, keyed by file name (e.g. "all.html").
	// Each entry is a clone of the base layout with that page's "content" block parsed in.
	pages map[string]*template.Template
	// customPages holds the file names of the templates parsed from $OPENGIST_HOME/custom.
	customPages map[string]bool
}

// customPagePrefix marks a template name passed to Render as a file from
// $OPENGIST_HOME/custom (e.g. "custom/legal.html"). Such a name only resolves to
// that file, never to a built-in page, layout or partial.
const customPagePrefix = "custom/"

func (t *Template) Render(w io.Writer, name string, data interface{}, _ echo.Context) error {
	if customName, ok := strings.CutPrefix(name, customPagePrefix); ok {
		if !t.customPages[customName] {
			return fmt.Errorf("custom template %q not found", customName)
		}
		return t.templates.ExecuteTemplate(w, customName, data)
	}
	if tmpl, ok := t.pages[name]; ok {
		return tmpl.ExecuteTemplate(w, "base", data)
	}
	return t.templates.ExecuteTemplate(w, name, data)
}

var re = regexp.MustCompile("[^a-z0-9]+")

func (s *Server) setFuncMap() {
	fm := template.FuncMap{
		"split":     strings.Split,
		"indexByte": strings.IndexByte,
		"toInt": func(i string) int {
			val, _ := strconv.Atoi(i)
			return val
		},
		"inc": func(i int) int {
			return i + 1
		},
		"splitGit": func(i string) []string {
			return strings.FieldsFunc(i, func(r rune) bool {
				return r == ',' || r == ' '
			})
		},
		"lines": func(i string) []string {
			return strings.Split(i, "\n")
		},
		"isMarkdown": func(i string) bool {
			return strings.ToLower(filepath.Ext(i)) == ".md"
		},
		"isMermaid": func(i string) bool {
			return strings.ToLower(filepath.Ext(i)) == ".mmd"
		},
		"isJupyter": func(i string) bool {
			return strings.ToLower(filepath.Ext(i)) == ".ipynb"
		},
		"httpStatusText": http.StatusText,
		"loadedTime": func(startTime time.Time) string {
			return fmt.Sprint(time.Since(startTime).Nanoseconds()/1e6) + "ms"
		},
		"slug": func(s string) string {
			return strings.Trim(re.ReplaceAllString(strings.ToLower(s), "-"), "-")
		},
		"avatarUrl": func(user *db.User, noGravatar bool) string {
			if user.HasUploadedAvatar() {
				return fmt.Sprintf("%s/avatar/%s", config.C.ExternalUrl, user.AvatarURL)
			}

			if user.AvatarURL != "" {
				return user.AvatarURL
			}

			if user.MD5Hash != "" && !noGravatar {
				return "https://www.gravatar.com/avatar/" + user.MD5Hash + "?d=identicon&s=200"
			}

			return ""
		},
		"shouldGenerateAvatar": func(user *db.User, noGravatar bool) bool {
			if user == nil {
				return true
			}
			return user.AvatarURL == "" && (user.MD5Hash == "" || noGravatar)
		},
		"asset": func(file string) string {
			if s.dev {
				return "http://localhost:16157/" + file
			}
			return config.C.ExternalUrl + "/" + context.ManifestEntries[file].File
		},
		"assetCss": func(file string) string {
			if s.dev {
				return "http://localhost:16157/" + file
			}
			return config.C.ExternalUrl + "/" + context.ManifestEntries[file].Css[0]
		},
		"custom": func(file string) string {
			assetpath, err := url.JoinPath("/", "assets", file)
			if err != nil {
				log.Error().Err(err).Msgf("Failed to join path for custom file %s", file)
			}
			return config.C.ExternalUrl + assetpath
		},
		"dev": func() bool {
			return s.dev
		},
		"visibilityStr": func(visibility db.Visibility, lowercase bool) string {
			s := "Public"
			switch visibility {
			case 1:
				s = "Unlisted"
			case 2:
				s = "Private"
			}

			if lowercase {
				return strings.ToLower(s)
			}
			return s
		},
		"unescape": htmlpkg.UnescapeString,
		"join": func(s ...string) string {
			return strings.Join(s, "")
		},
		"toStr": func(i interface{}) string {
			return fmt.Sprint(i)
		},
		"safe": func(s string) template.HTML {
			return template.HTML(s)
		},
		"dict": func(values ...interface{}) (map[string]interface{}, error) {
			if len(values)%2 != 0 {
				return nil, errors.New("invalid dict call")
			}
			dict := make(map[string]interface{})
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					return nil, errors.New("dict keys must be strings")
				}
				dict[key] = values[i+1]
			}
			return dict, nil
		},
		"addMetadataToSearchQuery": addMetadataToSearchQuery,
		"indexEnabled":             index.IndexEnabled,
		"isUrl": func(s string) bool {
			_, err := url.ParseRequestURI(s)
			return err == nil
		},
		"topicsToStr": func(topics []db.GistTopic) string {
			str := ""
			for i, topic := range topics {
				if i > 0 {
					str += " "
				}
				str += topic.Topic
			}
			return str
		},
		// ogText collapses all whitespace (newlines, tabs, multiple spaces) into
		// single spaces and truncates to maxRunes runes, appending an ellipsis when
		// truncated. Used to build clean values for Open Graph / Twitter meta tags
		// from multi-line gist descriptions or code previews.
		"ogText": func(s string, maxRunes int) string {
			collapsed := strings.Join(strings.Fields(s), " ")
			runes := []rune(collapsed)
			if len(runes) <= maxRunes {
				return collapsed
			}
			return string(runes[:maxRunes]) + "\u2026"
		},
		"hexToRgb": func(hex string) string {
			h, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
			return fmt.Sprintf("%d, %d, %d,", (h>>16)&0xFF, (h>>8)&0xFF, h&0xFF)
		},
		"humanTimeDiff": func(t int64) string {
			return humanize.Time(time.Unix(t, 0))
		},
		"humanTimeDiffStr": func(timestamp string) string {
			t, _ := strconv.ParseInt(timestamp, 10, 64)
			return humanize.Time(time.Unix(t, 0))
		},
		"humanDate": func(t int64) string {
			return time.Unix(t, 0).Format("02/01/2006 15:04")
		},
		"humanDateOnly": func(t int64) string {
			return time.Unix(t, 0).Format("02/01/2006")
		},
		"mainTheme": func(theme *db.UserStyleDTO) string {
			if theme == nil {
				return "auto"
			}

			if theme.Theme == "" {
				return "auto"
			}

			return theme.Theme
		},
	}

	base := template.Must(template.New("base").Funcs(fm).ParseFS(templates.Files, "layouts/*.html", "partials/*.html"))
	pagePaths, err := fs.Glob(templates.Files, "pages/*.html")
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to glob new page templates")
	}
	pages := make(map[string]*template.Template, len(pagePaths))
	for _, p := range pagePaths {
		cloned := template.Must(base.Clone())
		pages[filepath.Base(p)] = template.Must(cloned.ParseFS(templates.Files, p))
	}

	customTemplates := template.Must(base.Clone())
	customPattern := filepath.Join(config.GetHomeDir(), "custom", "*.html")
	matches, err := filepath.Glob(customPattern)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to check for custom templates")
	}
	customPages := make(map[string]bool, len(matches))
	if len(matches) > 0 {
		customTemplates, err = customTemplates.ParseFiles(matches...)
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to parse custom templates")
		}
		for _, m := range matches {
			customPages[filepath.Base(m)] = true
		}
	}

	s.echo.Renderer = &Template{
		templates:   customTemplates,
		pages:       pages,
		customPages: customPages,
	}
}

// addMetadataToSearchQuery sets key to value in a search query, keeping its free
// text and its other filters.
func addMetadataToSearchQuery(input, key, value string) string {
	metadata := handlers.ParseSearchQueryStr(input)
	// extract free-text content and remove it from metadata
	content := strings.TrimSpace(metadata["all"] + " " + metadata["default"])
	delete(metadata, "all")
	delete(metadata, "default")

	metadata[key] = value

	var resultBuilder strings.Builder
	resultBuilder.WriteString(content)

	for _, k := range slices.Sorted(maps.Keys(metadata)) {
		resultBuilder.WriteString(" ")
		resultBuilder.WriteString(k)
		resultBuilder.WriteString(":")
		resultBuilder.WriteString(metadata[k])
	}

	return strings.TrimSpace(resultBuilder.String())
}

func (s *Server) parseManifestEntries() {
	entries, err := parseManifest(public.Files)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to load manifest.json")
	}
	context.ManifestEntries = entries
}

func parseManifest(files fs.FS) (map[string]context.Asset, error) {
	file, err := files.Open(".vite/manifest.json")
	if err != nil {
		return nil, err
	}
	defer file.Close()

	byteValue, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}

	entries := make(map[string]context.Asset)
	if err = gojson.Unmarshal(byteValue, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}
