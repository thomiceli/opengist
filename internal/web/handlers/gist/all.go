package gist

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/index"
	"github.com/thomiceli/opengist/internal/render"
	"github.com/thomiceli/opengist/internal/web/context"
	"github.com/thomiceli/opengist/internal/web/handlers"
	"gorm.io/gorm"
)

func AllGists(ctx *context.Context) error {
	var err error
	var urlPage string

	fromUserStr := ctx.Param("user")
	userLogged := ctx.User
	pageInt := handlers.GetPage(ctx)
	mode := ctx.GetData("mode")

	sort := "created"
	order := "desc"

	// Some feeds (e.g. "recently liked" / "recently forked") have a fixed order:
	// creation time descending, ignoring the user's default-sort style and the
	// sort/order query params. The template hides the sort dropdown when sortable
	// is false.
	sortable := mode != "all-liked" && mode != "all-forked"
	ctx.SetData("sortable", sortable)

	if sortable {
		if userLogged != nil {
			if style := userLogged.GetStyle(); style != nil {
				if style.DefaultSort == "updated" {
					sort = "updated"
				}
				if style.DefaultOrder == "asc" {
					order = "asc"
				}
			}
		}

		if ctx.QueryParam("sort") == "updated" {
			sort = "updated"
		} else if ctx.QueryParam("sort") == "created" {
			sort = "created"
		}

		if ctx.QueryParam("order") == "asc" {
			order = "asc"
		} else if ctx.QueryParam("order") == "desc" {
			order = "desc"
		}
	}

	sortText := ctx.TrH("gist.list.sort-by-" + sort)
	orderText := ctx.TrH("gist.list.order-by-" + order)

	pagination := &handlers.PaginationParams{
		Sort:  sort,
		Order: order,
	}

	ctx.SetData("sort", sortText)
	ctx.SetData("order", orderText)

	perPage := config.C.PaginationPerPage

	var gists []*db.Gist
	var currentUserId uint
	if userLogged != nil {
		currentUserId = userLogged.ID
	} else {
		currentUserId = 0
	}

	if fromUserStr == "" {
		switch mode {
		case "search":
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.search-results"))
			ctx.SetData("searchQuery", ctx.QueryParam("q"))
			pagination.Query = ctx.QueryParam("q")
			urlPage = "-/search"
			gists, err = db.GetAllGistsFromSearch(currentUserId, ctx.QueryParam("q"), pageInt-1, sort, order, "", perPage)
		case "topics":
			topic := ctx.Param("topic")
			if decoded, err := url.PathUnescape(topic); err == nil {
				topic = decoded
			}
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.topic-results-topic", topic))
			ctx.SetData("topic", topic)
			urlPage = "-/topics/" + topic

			if languages, err := db.GetGistLanguagesByTopic(currentUserId, topic); err != nil {
				return ctx.ErrorRes(500, "Error fetching languages", err)
			} else {
				ctx.SetData("languages", languages)
			}

			title, language, visibility, topics := readGistFilters(ctx, pagination)
			gists, _, err = db.GetAllGistsByTopicFiltered(currentUserId, topic, title, language, visibility, topics, pageInt-1, sort, order, perPage)
		case "all":
			ctx.SetData("currentPage", "all")
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.all"))
			urlPage = "-/all"

			if languages, err := db.GetGistLanguages(currentUserId); err != nil {
				return ctx.ErrorRes(500, "Error fetching languages", err)
			} else {
				ctx.SetData("languages", languages)
			}

			title, language, visibility, topics := readGistFilters(ctx, pagination)
			gists, _, err = db.GetAllGistsForCurrentUserFiltered(currentUserId, title, language, visibility, topics, pageInt-1, sort, order, perPage)
		case "all-liked":
			ctx.SetData("currentPage", "recently-liked")
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.recently-liked"))
			urlPage = "-/liked"
			gists, err = db.GetAllGistsLiked(currentUserId, nil, pageInt-1, sort, order, perPage+1, perPage)
		case "all-forked":
			ctx.SetData("currentPage", "recently-forked")
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.recently-forked"))
			urlPage = "-/forked"
			gists, err = db.GetAllGistsForked(currentUserId, nil, pageInt-1, sort, order, perPage+1, perPage)
		}
	} else {
		var fromUser *db.User
		var count int64

		fromUser, err = db.GetUserByUsername(fromUserStr)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ctx.NotFound("User not found")
			}
			return ctx.ErrorRes(500, "Error fetching user", err)
		}
		ctx.SetData("fromUser", fromUser)

		// Highlight "My gists" on any of the logged-in user's own tabs
		// (gists, liked, forked).
		if userLogged != nil && fromUserStr == userLogged.Username {
			ctx.SetData("currentPage", "mine")
		}

		if countFromUser, err := db.CountAllGistsFromUser(fromUser.ID, currentUserId); err != nil {
			return ctx.ErrorRes(500, "Error counting gists", err)
		} else {
			ctx.SetData("countFromUser", countFromUser)
		}

		if countLiked, err := db.CountAllGistsLikedByUser(fromUser.ID, currentUserId); err != nil {
			return ctx.ErrorRes(500, "Error counting liked gists", err)
		} else {
			ctx.SetData("countLiked", countLiked)
		}

		if countForked, err := db.CountAllGistsForkedByUser(fromUser.ID, currentUserId); err != nil {
			return ctx.ErrorRes(500, "Error counting forked gists", err)
		} else {
			ctx.SetData("countForked", countForked)
		}

		switch mode {
		case "liked":
			urlPage = fromUserStr + "/-/liked"
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.all-liked-by", fromUserStr))
			gists, err = db.GetAllGistsLikedByUser(fromUser.ID, currentUserId, nil, pageInt-1, sort, order, perPage+1, perPage)
		case "forked":
			urlPage = fromUserStr + "/-/forked"
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.all-forked-by", fromUserStr))
			gists, err = db.GetAllGistsForkedByUser(fromUser.ID, currentUserId, nil, pageInt-1, sort, order, perPage+1, perPage)
		case "fromUser":
			urlPage = fromUserStr

			if languages, err := db.GetGistLanguagesForUser(fromUser.ID, currentUserId); err != nil {
				return ctx.ErrorRes(500, "Error fetching languages", err)
			} else {
				ctx.SetData("languages", languages)
			}
			title, language, visibility, topics := readGistFilters(ctx, pagination)
			ctx.SetData("htmlTitle", ctx.TrH("gist.list.all-from", fromUserStr))
			gists, count, err = db.GetAllGistsFromUser(fromUser.ID, currentUserId, title, language, visibility, topics, pageInt-1, sort, order, perPage)
			ctx.SetData("countFromUser", count)
		}
	}
	if err != nil {
		return ctx.ErrorRes(500, "Error fetching gists", err)
	}

	renderedGists := make([]*render.RenderedGist, 0, len(gists))
	for _, gist := range gists {
		rendered, err := render.HighlightGistPreview(gist)
		if err != nil {
			log.Error().Err(err).Msg("Error rendering gist preview for " + gist.Identifier() + " - " + gist.PreviewFilename)
		}
		renderedGists = append(renderedGists, &rendered)
	}

	if err = handlers.Paginate(ctx, renderedGists, pageInt, perPage, "gists", urlPage, 2, pagination); err != nil {
		return ctx.ErrorRes(404, ctx.Tr("error.page-not-found"), nil)
	}

	return ctx.Html("all.html")
}

// readGistFilters pulls the faceted filter query params (title, language,
// visibility, topics) shared by the explore "all"/"topics" feeds and the
// per-user gist list, mirrors them into pagination and template data, and
// returns the parsed values.
func readGistFilters(ctx *context.Context, pagination *handlers.PaginationParams) (title, language, visibility string, topics []string) {
	title = ctx.QueryParam("title")
	language = ctx.QueryParam("language")
	visibility = ctx.QueryParam("visibility")
	topicsStr := ctx.QueryParam("topics")
	topics = strings.Fields(topicsStr)
	if len(topics) > 10 {
		topics = topics[:10]
	}
	slices.Sort(topics)
	topics = slices.Compact(topics)

	pagination.Title = title
	pagination.Language = language
	pagination.Visibility = visibility
	pagination.Topics = topicsStr

	ctx.SetData("title", title)
	ctx.SetData("language", language)
	ctx.SetData("visibility", visibility)
	ctx.SetData("topics", topicsStr)
	return
}

// Search handles the search page for gists.
//
// It takes a query parameter "q" which is a search query in the format:
// "user:username title:title description:description filename:filename language:language topic:topic"
//
// It also takes a page parameter "page" which is the page number to display.
//
// It returns an error if the search query is invalid or if the page number is invalid.
//
// It returns the search results as a list of rendered gists, along with the total number of results, the languages found, and the search query.
//
// The search results are paginated according to the pagination.per-page setting.
func Search(ctx *context.Context) error {
	var err error

	pagination := &handlers.PaginationParams{
		Query: ctx.QueryParam("q"),
	}

	metadata := handlers.ParseSearchQueryStr(ctx.QueryParam("q"))
	pageInt := handlers.GetPage(ctx)

	var currentUserId uint
	userLogged := ctx.User
	if userLogged != nil {
		currentUserId = userLogged.ID
	} else {
		currentUserId = 0
	}

	perPage := config.C.PaginationPerPage

	// Search gists in the index and fetch the gists IDs from the database
	gistsIds, nbHits, langs, err := index.SearchGists(index.SearchGistMetadata{
		Username:    metadata["user"],
		Title:       metadata["title"],
		Description: metadata["description"],
		Filename:    metadata["filename"],
		Extension:   metadata["extension"],
		Language:    metadata["language"],
		Topic:       metadata["topic"],
		Content:     metadata["content"],
		All:         metadata["all"],
		Default:     metadata["default"],
	}, currentUserId, pageInt, perPage)
	if err != nil {
		return ctx.ErrorRes(500, "Error searching gists", err)
	}

	// The index returns a page of perPage IDs, plus the first ID of the next
	// page if there is one. Page existence and navigation are based on these
	// IDs, since some of their gists may not be shown below.
	hasNext := len(gistsIds) > perPage
	if hasNext {
		gistsIds = gistsIds[:perPage]
	}
	if len(gistsIds) == 0 && pageInt != 1 {
		return ctx.ErrorRes(404, ctx.Tr("error.page-not-found"), nil)
	}

	gists, err := db.GetAllGistsByIds(gistsIds)
	if err != nil {
		return ctx.ErrorRes(500, "Error fetching gists", err)
	}

	// The index is updated asynchronously and can be out of date, so only keep
	// the gists the current user is allowed to see (public or their own). The
	// hit count and language facets from the index still count the others.
	gists = slices.DeleteFunc(gists, func(gist *db.Gist) bool {
		return gist.Private != db.PublicVisibility && gist.UserID != currentUserId
	})

	renderedGists := make([]*render.RenderedGist, 0, len(gists))
	for _, gist := range gists {
		rendered, err := render.HighlightGistPreview(gist)
		if err != nil {
			log.Error().Err(err).Msg("Error rendering gist preview for " + gist.Identifier() + " - " + gist.PreviewFilename)
		}
		renderedGists = append(renderedGists, &rendered)
	}

	handlers.SetPagination(ctx, pageInt, hasNext, "-/search", 2, pagination)
	ctx.SetData("gists", renderedGists)

	ctx.SetData("htmlTitle", ctx.TrH("gist.list.search-results"))
	ctx.SetData("nbHits", nbHits)
	ctx.SetData("langs", langs)
	ctx.SetData("searchQuery", ctx.QueryParam("q"))
	return ctx.Html("search.html")
}
