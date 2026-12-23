package settings

import (
	"crypto/md5"
	"fmt"
	"strings"
	"time"

	"github.com/thomiceli/opengist/internal/auth"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/git"
	"github.com/thomiceli/opengist/internal/i18n"
	opengistssh "github.com/thomiceli/opengist/internal/ssh"
	"github.com/thomiceli/opengist/internal/validator"
	"github.com/thomiceli/opengist/internal/web/context"
)

func EmailProcess(ctx *context.Context) error {
	user := ctx.User
	if !user.CanChangeEmail() {
		ctx.AddFlash(ctx.Tr("error.username-email-change-disabled"), "error")
		return ctx.RedirectTo("/-/settings")
	}

	email := ctx.FormValue("email")
	// the user could not correct it afterwards
	if config.C.DisableChangeUsernameEmail && validator.NewValidator().Var(email, "omitempty,email") != nil {
		ctx.AddFlash(ctx.Tr("validation.invalid", ctx.Tr("settings.email")), "error")
		return ctx.RedirectTo("/-/settings")
	}

	var hash string

	if email == "" {
		// generate random md5 string
		hash = fmt.Sprintf("%x", md5.Sum([]byte(time.Now().String())))
	} else {
		hash = fmt.Sprintf("%x", md5.Sum([]byte(strings.ToLower(strings.TrimSpace(email)))))
	}

	user.Email = strings.ToLower(email)
	user.MD5Hash = hash

	if err := user.Update(); err != nil {
		return ctx.ErrorRes(500, "Cannot update email", err)
	}

	ctx.AddFlash(ctx.Tr("flash.user.email-updated"), "success")
	return ctx.RedirectTo("/-/settings")
}

func AccountDeleteProcess(ctx *context.Context) error {
	user := ctx.User

	if err := user.Delete(); err != nil {
		return ctx.ErrorRes(500, "Cannot delete this user", err)
	}
	opengistssh.SyncAuthorizedKeysLogged()

	return ctx.RedirectTo("/-/all")
}

func UsernameProcess(ctx *context.Context) error {
	// with proxy authentication, the username ties the account to a proxy user:
	// renaming would hand it, with its tokens and SSH keys, to whoever has the
	// new name at the proxy
	if auth.ProxyAuthEnabled() {
		ctx.AddFlash(ctx.Tr("error.username-change-disabled"), "error")
		return ctx.RedirectTo("/-/settings")
	}
	if config.C.DisableChangeUsernameEmail {
		ctx.AddFlash(ctx.Tr("error.username-email-change-disabled"), "error")
		return ctx.RedirectTo("/-/settings")
	}

	user := ctx.User

	dto := new(db.UserUsernameDTO)
	if err := ctx.Bind(dto); err != nil {
		return ctx.ErrorRes(400, ctx.Tr("error.cannot-bind-data"), err)
	}

	if err := ctx.Validate(dto); err != nil {
		ctx.AddFlash(validator.ValidationMessages(&err, ctx.GetData("locale").(*i18n.Locale)), "error")
		return ctx.RedirectTo("/-/settings")
	}

	if !strings.EqualFold(dto.Username, user.Username) {
		if exists, err := db.UserExists(dto.Username); err != nil || exists {
			ctx.AddFlash(ctx.Tr("flash.auth.username-exists"), "error")
			return ctx.RedirectTo("/-/settings")
		}
	}

	if err := git.RenameUserDirectory(user.Username, dto.Username); err != nil {
		return ctx.ErrorRes(500, "Cannot rename user directory", err)
	}

	user.Username = dto.Username

	if err := user.Update(); err != nil {
		return ctx.ErrorRes(500, "Cannot update username", err)
	}

	ctx.AddFlash(ctx.Tr("flash.user.username-updated"), "success")
	return ctx.RedirectTo("/-/settings")
}
