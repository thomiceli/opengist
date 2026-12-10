package server

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/index"
	"github.com/thomiceli/opengist/internal/web/context"
	"github.com/thomiceli/opengist/internal/web/handlers/admin"
	"github.com/thomiceli/opengist/internal/web/handlers/api"
	apiv1 "github.com/thomiceli/opengist/internal/web/handlers/api/v1"
	"github.com/thomiceli/opengist/internal/web/handlers/auth"
	"github.com/thomiceli/opengist/internal/web/handlers/gist"
	"github.com/thomiceli/opengist/internal/web/handlers/git"
	"github.com/thomiceli/opengist/internal/web/handlers/health"
	"github.com/thomiceli/opengist/internal/web/handlers/ipc"
	"github.com/thomiceli/opengist/internal/web/handlers/settings"
	"github.com/thomiceli/opengist/public"
)

func (s *Server) registerRoutes() {
	r := NewRouter(s.echo.Group(""))

	{
		r.GET("/", gist.Create, logged)
		r.POST("/", gist.ProcessCreate, logged)
		r.POST("/preview", gist.Preview, logged)
		r.POST("/upload", gist.Upload, logged, checkFileUploadEnabled)
		r.DELETE("/upload/:uuid", gist.DeleteUpload, logged, checkFileUploadEnabled)

		// HEAD "/healthcheck" returns the health status code without a body, for
		// uptime monitors and load balancers probing the endpoint (e.g. `curl -I`).
		r.HEAD("/healthcheck", health.Healthcheck)
		r.GET("/healthcheck", health.Healthcheck)

		r.Static("/avatar", settings.AvatarsDir())

		r.GET("/-/register", auth.Register)
		r.POST("/-/register", auth.ProcessRegister)
		r.GET("/-/login", auth.Login)
		r.POST("/-/login", auth.ProcessLogin)
		r.POST("/-/logout", auth.Logout)
		r.GET("/oauth/register", auth.OauthRegister, inOAuthRegisterSession)
		r.POST("/oauth/register", auth.ProcessOauthRegister, inOAuthRegisterSession)
		r.GET("/oauth/:provider", auth.Oauth)
		r.GET("/oauth/:provider/callback", auth.OauthCallback)
		r.POST("/oauth/:provider/unlink", auth.OauthUnlink, logged)
		r.POST("/webauthn/bind", auth.BeginWebAuthnBinding, logged)
		r.POST("/webauthn/bind/finish", auth.FinishWebAuthnBinding, logged)
		r.POST("/webauthn/login", auth.BeginWebAuthnLogin)
		r.POST("/webauthn/login/finish", auth.FinishWebAuthnLogin)
		r.POST("/webauthn/assertion", auth.BeginWebAuthnAssertion, inMFASession)
		r.POST("/webauthn/assertion/finish", auth.FinishWebAuthnAssertion, inMFASession)
		r.GET("/mfa", auth.Mfa, inMFASession)
		r.POST("/mfa/totp/assertion", auth.AssertTotp, inMFASession)

		sA := r.SubGroup("/-/settings")
		{
			sA.Use(logged)
			sA.GET("", settings.UserAccount)
			sA.GET("/authentication", settings.UserAuthentication)
			sA.GET("/ssh", settings.UserSSHKeys)
			sA.GET("/style", settings.UserStyle)
			sA.POST("/style", settings.ProcessUserStyle)
			sA.POST("/email", settings.EmailProcess)
			sA.POST("/avatar", settings.AvatarProcess)
			sA.DELETE("/avatar", settings.AvatarDelete)
			sA.DELETE("/account", settings.AccountDeleteProcess)
			sA.POST("/ssh-keys", settings.SshKeysProcess)
			sA.DELETE("/ssh-keys/:id", settings.SshKeysDelete)
			sA.GET("/access-tokens", settings.AccessTokens)
			sA.POST("/access-tokens", settings.AccessTokensProcess)
			sA.DELETE("/access-tokens/:id", settings.AccessTokensDelete)
			sA.DELETE("/passkeys/:id", settings.PasskeyDelete)
			sA.PUT("/password", settings.PasswordProcess)
			sA.PUT("/username", settings.UsernameProcess)
			sA.GET("/totp/generate", auth.BeginTotp)
			sA.POST("/totp/generate", auth.FinishTotp)
			sA.DELETE("/totp", auth.DisableTotp)
			sA.POST("/totp/regenerate", auth.RegenerateTotpRecoveryCodes)
		}

		sB := r.SubGroup("/-/admin-panel")
		{
			sB.Use(adminPermission)
			sB.GET("", admin.AdminIndex)
			sB.GET("/users", admin.AdminUsers)
			sB.POST("/users/:user/delete", admin.AdminUserDelete)
			sB.GET("/gists", admin.AdminGists)
			sB.POST("/gists/:gist/delete", admin.AdminGistDelete)
			sB.GET("/invitations", admin.AdminInvitations)
			sB.POST("/invitations", admin.AdminInvitationsCreate)
			sB.POST("/invitations/:id/delete", admin.AdminInvitationsDelete)
			sB.GET("/actions", admin.AdminActions)
			sB.POST("/sync-fs", admin.AdminSyncReposFromFS)
			sB.POST("/sync-db", admin.AdminSyncReposFromDB)
			sB.POST("/gc-repos", admin.AdminGcRepos)
			sB.POST("/sync-previews", admin.AdminSyncGistPreviews)
			sB.POST("/reset-hooks", admin.AdminResetHooks)
			sB.POST("/index-gists", admin.AdminIndexGists)
			sB.POST("/sync-languages", admin.AdminSyncGistLanguages)
			sB.POST("/delete-expired-gists", admin.AdminDeleteExpiredGists)
			sB.POST("/sync-ssh-keys", admin.AdminSyncSSHKeys)
			sB.POST("/delete-orphaned-uploads", admin.AdminDeleteOrphanedUploads)
			sB.GET("/configuration", admin.AdminConfig)
			sB.PUT("/set-config", admin.AdminSetConfig)
		}

		if config.C.HttpGit {
			r.Any("/init/*", git.GitHttp, gistNewPushSoftInit)
		}

		apiV1 := r.SubGroup("/api")
		{
			apiV1.Use(apiBindAuth)

			// Single-gist reads: blocked when RequireLogin is set, unless
			// AllowGistsWithoutLogin lets anonymous callers view individual gists.
			single := apiV1.SubGroup("", makeApiCheckRequireLogin(true))
			{
				single.GET("/gists/:uuid", apiv1.GetGist)
				single.PATCH("/gists/:uuid", apiv1.UpdateGist, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
				single.DELETE("/gists/:uuid", apiv1.DeleteGist, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
				single.GET("/gists/:uuid/commits", apiv1.ListCommits)
				single.GET("/gists/:uuid/:sha", apiv1.GetGistRevision)
				single.GET("/gists/:uuid/forks", apiv1.ListForks)
				single.POST("/gists/:uuid/forks", apiv1.ForkGist, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
				single.GET("/gists/:uuid/like", apiv1.CheckLike, apiRequireAuth)
				single.GET("/gists/:uuid/star", apiv1.CheckLike, apiRequireAuth)
				single.PUT("/gists/:uuid/like", apiv1.ToggleLike, apiRequireAuth, apiScope(db.ScopeUser, db.ReadWritePermission))
				single.PUT("/gists/:uuid/star", apiv1.ToggleLike, apiRequireAuth, apiScope(db.ScopeUser, db.ReadWritePermission))
				single.GET("/gists/:uuid/files/:sha/:filename", apiv1.RawFile)
				single.GET("/gists/:uuid/comments", apiv1.ListComments, apiCommentsEnabled)
				single.POST("/gists/:uuid/comments", apiv1.CreateComment, apiCommentsEnabled, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
				single.GET("/gists/:uuid/comments/:id", apiv1.GetComment, apiCommentsEnabled)
				single.PATCH("/gists/:uuid/comments/:id", apiv1.UpdateComment, apiCommentsEnabled, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
				single.DELETE("/gists/:uuid/comments/:id", apiv1.DeleteComment, apiCommentsEnabled, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
			}

			// List/aggregate reads: blocked entirely when RequireLogin is set.
			multi := apiV1.SubGroup("", makeApiCheckRequireLogin(false))
			{
				multi.GET("/gists", apiv1.ListGists)
				multi.POST("/gists", apiv1.CreateGist, apiRequireAuth, apiScope(db.ScopeGist, db.ReadWritePermission))
				multi.GET("/gists/public", apiv1.ListPublicGists)
				multi.GET("/gists/liked", apiv1.ListLikedGists, apiRequireAuth)
				// /starred and /star are GitHub-compat aliases of the canonical
				// /liked and /like routes (same handlers); openapi.yaml mentions them
				// in a note but gives them no path entries of their own.
				multi.GET("/gists/starred", apiv1.ListLikedGists, apiRequireAuth)
				multi.GET("/gists/forked", apiv1.ListForkedGists, apiRequireAuth)

				multi.GET("/user", apiv1.GetUser, apiRequireAuth, apiScope(db.ScopeUser, db.ReadPermission))
				multi.PATCH("/user", apiv1.UpdateUser, apiRequireAuth, apiScope(db.ScopeUser, db.ReadWritePermission))
				multi.GET("/user/:id", apiv1.GetUserByID)
				multi.GET("/users/:username", apiv1.GetUserByUsername)
				multi.GET("/users/:username/gists", apiv1.ListUserGists)
				multi.GET("/users/:username/liked", apiv1.ListUserLikedGists)
				multi.GET("/users/:username/starred", apiv1.ListUserLikedGists)
				multi.GET("/users/:username/forked", apiv1.ListUserForkedGists)
			}

			apiV1.Any("", noRouteFoundApi)
		}
		r.GET("/api/openapi.yaml", api.OpenAPISpec)

		ipcGroup := r.SubGroup("/api/ipc", ipcAuth)
		ipcGroup.POST("/hook/pre-receive", ipc.PreReceive)
		ipcGroup.POST("/hook/post-receive", ipc.PostReceive)
		ipcGroup.POST("/ssh/keys", ipc.SSHKeys)
		ipcGroup.POST("/ssh/command", ipc.SSHCommand)

		r.Any("/api/*", noRouteFoundApi)

		r.GET("/-/all", gist.AllGists, checkRequireLogin, setAllGistsMode("all"))
		r.GET("/-/liked", gist.AllGists, checkRequireLogin, setAllGistsMode("all-liked"))
		r.GET("/-/forked", gist.AllGists, checkRequireLogin, setAllGistsMode("all-forked"))
		r.GET("/-/topics", gist.Topics, checkRequireLogin)
		r.GET("/-/users", gist.Users, checkRequireLogin)

		if index.IndexEnabled() {
			r.GET("/-/search", gist.Search, checkRequireLogin)
		} else {
			r.GET("/-/search", gist.AllGists, checkRequireLogin, setAllGistsMode("search"))
		}

		r.GET("/:user", gist.AllGists, checkRequireLogin, setAllGistsMode("fromUser"))
		r.GET("/:user/-/liked", gist.AllGists, checkRequireLogin, setAllGistsMode("liked"))
		r.GET("/:user/-/forked", gist.AllGists, checkRequireLogin, setAllGistsMode("forked"))

		r.GET("/-/topics/:topic", gist.AllGists, checkRequireLogin, setAllGistsMode("topics"))

		sC := r.SubGroup("/:user/:gistname")
		{
			sC.Use(makeCheckRequireLogin(true), gistInit)
			sC.GET("", gist.GistIndex)
			sC.GET("/rev/:revision", gist.GistIndex)
			sC.GET("/revisions", gist.Revisions)
			sC.GET("/archive/:revision", gist.DownloadZip)
			sC.POST("/visibility", gist.EditVisibility, logged, writePermission)
			sC.POST("/archive", gist.ToggleArchive, logged, writePermission)
			sC.POST("/delete", gist.DeleteGist, logged, writePermission)
			sC.GET("/raw/:revision/:file", gist.RawFile)
			sC.HEAD("/raw/:revision/:file", gist.RawFile)
			sC.GET("/download/:revision/:file", gist.DownloadFile)
			sC.HEAD("/download/:revision/:file", gist.DownloadFile)
			sC.GET("/settings", gist.GistSettings, logged, writePermission)
			sC.POST("/metadata", gist.EditMetadata, logged, writePermission, notArchived)
			sC.GET("/edit", gist.Edit, logged, writePermission, notArchived)
			sC.POST("/edit", gist.ProcessCreate, logged, writePermission, notArchived)
			sC.POST("/like", gist.Like, logged)
			sC.GET("/likes", gist.Likes, checkRequireLogin)
			sC.POST("/fork", gist.Fork, logged)
			sC.GET("/forks", gist.Forks, checkRequireLogin)
			sC.PUT("/checkbox", gist.Checkbox, logged, writePermission, notArchived)
			sC.GET("/comments", gist.Comments, commentsEnabled)
			sC.POST("/comments", gist.CreateComment, logged, commentsEnabled, notArchived)
			sC.GET("/comments/:id", gist.CommentPermalink, commentsEnabled)
			sC.POST("/comments/:id/edit", gist.EditComment, logged, commentsEnabled, notArchived)
			sC.POST("/comments/:id/delete", gist.DeleteComment, logged, commentsEnabled)
		}
	}

	customFs := os.DirFS(filepath.Join(config.GetHomeDir(), "custom"))
	r.GET("/assets/*", func(ctx *context.Context) error {
		if _, err := public.Files.Open(path.Join("assets", ctx.Param("*"))); !s.dev && err == nil {
			ctx.Response().Header().Set("Cache-Control", "public, max-age=31536000")
			ctx.Response().Header().Set("Expires", time.Now().AddDate(1, 0, 0).Format(http.TimeFormat))

			return echo.WrapHandler(http.FileServer(http.FS(public.Files)))(ctx)
		}

		// if the custom file is an .html template, render it
		if strings.HasSuffix(ctx.Param("*"), ".html") {
			if err := ctx.Html(customPagePrefix + ctx.Param("*")); err != nil {
				return ctx.NotFound("Page not found")
			}
			return nil
		}

		return echo.WrapHandler(http.StripPrefix("/assets/", http.FileServer(http.FS(customFs))))(ctx)
	})

	// Git HTTP routes
	if config.C.HttpGit {
		r.Any("/:user/:gistname/*", git.GitHttp, gistSoftInit)
	}

	r.Any("/*", noRouteFound)
}

// Router wraps echo.Group to provide custom Handler support
type Router struct {
	*echo.Group
}

func NewRouter(g *echo.Group) *Router {
	return &Router{Group: g}
}

func (r *Router) SubGroup(prefix string, m ...Middleware) *Router {
	echoMiddleware := make([]echo.MiddlewareFunc, len(m))
	for i, mw := range m {
		mw := mw // capture for closure
		echoMiddleware[i] = func(next echo.HandlerFunc) echo.HandlerFunc {
			return chain(func(c *context.Context) error {
				return next(c)
			}, mw).toEchoHandler()
		}
	}
	return NewRouter(r.Group.Group(prefix, echoMiddleware...))
}

func (r *Router) GET(path string, h Handler, m ...Middleware) {
	r.Group.GET(path, chain(h, m...).toEchoHandler())
}

func (r *Router) HEAD(path string, h Handler, m ...Middleware) {
	r.Group.HEAD(path, chain(h, m...).toEchoHandler())
}

func (r *Router) POST(path string, h Handler, m ...Middleware) {
	r.Group.POST(path, chain(h, m...).toEchoHandler())
}

func (r *Router) PUT(path string, h Handler, m ...Middleware) {
	r.Group.PUT(path, chain(h, m...).toEchoHandler())
}

func (r *Router) DELETE(path string, h Handler, m ...Middleware) {
	r.Group.DELETE(path, chain(h, m...).toEchoHandler())
}

func (r *Router) PATCH(path string, h Handler, m ...Middleware) {
	r.Group.PATCH(path, chain(h, m...).toEchoHandler())
}

func (r *Router) Any(path string, h Handler, m ...Middleware) {
	r.Group.Any(path, chain(h, m...).toEchoHandler())
}

func (r *Router) Use(middleware ...Middleware) {
	for _, m := range middleware {
		m := m // capture for closure
		r.Group.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
			return chain(func(c *context.Context) error {
				return next(c)
			}, m).toEchoHandler()
		})
	}
}
