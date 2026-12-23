package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/git"
	"gorm.io/gorm"
)

type User struct {
	ID                 uint   `gorm:"primaryKey"`
	Username           string `gorm:"uniqueIndex,size:191"`
	UsernameNormalized string `gorm:"index"`
	Password           string
	SessionVersion     uint // incremented when the user's credentials change, to log out the web sessions opened before
	IsAdmin            bool
	CreatedAt          int64
	Email              string
	MD5Hash            string // for gravatar, if no Email is specified, the value is random
	AvatarURL          string // an absolute URL (from an OAuth provider) or a bare filename for a manually uploaded avatar stored under {home}/avatars/users
	GithubID           string
	GitlabID           string
	GiteaID            string
	OIDCID             string `gorm:"column:oidc_id"`
	StylePreferences   string

	Gists               []Gist               `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:UserID"`
	SSHKeys             []SSHKey             `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:UserID"`
	Liked               []Gist               `gorm:"many2many:likes;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	WebAuthnCredentials []WebAuthnCredential `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:UserID"`
	AccessTokens        []AccessToken        `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:UserID"`
	GistComments        []GistComment        `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:UserID"`
}

func (user *User) BeforeSave(_ *gorm.DB) error {
	user.UsernameNormalized = strings.ToLower(user.Username)
	return nil
}

func (user *User) BeforeDelete(tx *gorm.DB) error {
	// Decrement likes counter using derived table
	err := tx.Exec(`
		UPDATE gists 
		SET nb_likes = nb_likes - 1
		WHERE id IN (
			SELECT gist_id 
			FROM (
				SELECT gist_id 
				FROM likes 
				WHERE user_id = ?
			) AS derived_likes
		)
	`, user.ID).Error
	if err != nil {
		return err
	}

	// Decrement forks counter using derived table
	err = tx.Exec(`
		UPDATE gists 
		SET nb_forks = nb_forks - 1
		WHERE id IN (
			SELECT forked_id 
			FROM (
				SELECT forked_id 
				FROM gists 
				WHERE user_id = ? AND forked_id IS NOT NULL
			) AS derived_forks
		)
	`, user.ID).Error
	if err != nil {
		return err
	}

	// Decrement comments counter of the gists the user commented on
	err = tx.Exec(`
		UPDATE gists
		SET nb_comments = nb_comments - (
			SELECT count(*)
			FROM gist_comments
			WHERE gist_comments.gist_id = gists.id AND gist_comments.user_id = ?
		)
		WHERE id IN (
			SELECT gist_id
			FROM (
				SELECT gist_id
				FROM gist_comments
				WHERE user_id = ?
			) AS derived_comments
		)
	`, user.ID, user.ID).Error
	if err != nil {
		return err
	}

	err = tx.Where("user_id = ?", user.ID).Delete(&GistComment{}).Error
	if err != nil {
		return err
	}

	err = tx.Where("user_id = ?", user.ID).Delete(&SSHKey{}).Error
	if err != nil {
		return err
	}

	err = tx.Where("user_id = ?", user.ID).Delete(&WebAuthnCredential{}).Error
	if err != nil {
		return err
	}

	err = tx.Where("user_id = ?", user.ID).Delete(&AccessToken{}).Error
	if err != nil {
		return err
	}

	err = tx.Session(&gorm.Session{NewDB: true, SkipHooks: true}).Where("user_id = ?", user.ID).Delete(&Gist{}).Error
	if err != nil {
		return err
	}

	// Delete user directory
	if err = git.DeleteUserDirectory(user.Username); err != nil {
		return err
	}

	// Delete uploaded avatar, if any
	if user.HasUploadedAvatar() {
		_ = os.Remove(filepath.Join(config.GetHomeDir(), "avatars", "users", filepath.Base(user.AvatarURL)))
	}

	return nil
}

func UserExists(username string) (bool, error) {
	var count int64
	err := db.Model(&User{}).Where("username_normalized = ?", strings.ToLower(username)).Count(&count).Error
	return count > 0, err
}

func GetAllUsers(offset int, perPage int) ([]*User, error) {
	var users []*User
	err := db.
		Limit(perPage + 1).
		Offset(offset * perPage).
		Order("id asc").
		Find(&users).Error

	return users, err
}

// UserWithNbGists is a user together with the number of gists they own that are
// visible to the viewer (public gists, plus the viewer's own private ones).
type UserWithNbGists struct {
	*User
	NbGists int64
}

// GetUsersWithGistCounts returns a paginated, sorted page of users for the
// explore "Users" list, each annotated with how many gists they own that are
// visible to currentUserId. When query is non-empty, users are filtered to those
// whose username contains it (case-insensitive). sortColumn must be a
// whitelisted column name ("username_normalized" or "created_at") and order
// "asc" or "desc"; both are validated by the caller. limit is typically
// perPage+1 so callers can detect a following page.
func GetUsersWithGistCounts(currentUserId uint, query string, offset int, limit int, perPage int, sortColumn string, order string) ([]*UserWithNbGists, error) {
	var users []*User
	stmt := db.Model(&User{})
	if query != "" {
		stmt = stmt.Where("username_normalized LIKE ?", "%"+strings.ToLower(query)+"%")
	}
	if err := stmt.
		Order(sortColumn + " " + order).
		Limit(limit).
		Offset(offset * perPage).
		Find(&users).Error; err != nil {
		return nil, err
	}

	result := make([]*UserWithNbGists, 0, len(users))
	if len(users) == 0 {
		return result, nil
	}

	ids := make([]uint, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}

	type countRow struct {
		UserID uint
		Count  int64
	}
	var rows []countRow
	if err := db.Model(&Gist{}).
		Select("user_id, count(*) as count").
		Where("user_id IN ?", ids).
		Scopes(notExpired).
		Where("private = 0 or user_id = ?", currentUserId).
		Group("user_id").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	counts := make(map[uint]int64, len(rows))
	for _, r := range rows {
		counts[r.UserID] = r.Count
	}

	for _, u := range users {
		result = append(result, &UserWithNbGists{User: u, NbGists: counts[u.ID]})
	}

	return result, nil
}

func GetUserByUsername(username string) (*User, error) {
	user := new(User)
	err := db.
		Where("username_normalized = ?", strings.ToLower(username)).
		First(&user).Error
	return user, err
}

// GetUsersByUsername returns every user whose normalized username matches
// username, oldest first. Several users can match: the database collation may
// ignore accents, lowercasing turns a Kelvin sign into "k", and not every
// database has a unique index on usernames.
func GetUsersByUsername(username string) ([]*User, error) {
	var users []*User
	err := db.
		Where("username_normalized = ?", strings.ToLower(username)).
		Order("id asc").
		Find(&users).Error
	return users, err
}

func GetUserById(userId uint) (*User, error) {
	user := new(User)
	err := db.
		Where("id = ?", userId).
		First(&user).Error
	return user, err
}

func GetUsersFromEmails(emailsSet map[string]struct{}) (map[string]*User, error) {
	var users []*User

	emails := make([]string, 0, len(emailsSet))
	for email := range emailsSet {
		emails = append(emails, email)
	}

	err := db.
		Where("email IN ?", emails).
		Find(&users).Error
	if err != nil {
		return nil, err
	}

	userMap := make(map[string]*User)
	for _, user := range users {
		userMap[user.Email] = user
	}

	return userMap, nil
}

func GetUserFromSSHKey(sshKey string) (*User, error) {
	user := new(User)
	err := db.
		Joins("JOIN ssh_keys ON users.id = ssh_keys.user_id").
		Where("ssh_keys.content = ?", sshKey).
		First(&user).Error
	return user, err
}

func SSHKeyExistsForUser(sshKey string, userId uint) (*SSHKey, error) {
	key := new(SSHKey)
	err := db.
		Where("content = ?", sshKey).
		Where("user_id = ?", userId).
		First(&key).Error

	return key, err
}

func GetUserByProvider(id string, provider string) (*User, error) {
	user := new(User)
	var err error
	switch provider {
	case "github":
		err = db.Where("github_id = ?", id).First(&user).Error
	case "gitlab":
		err = db.Where("gitlab_id = ?", id).First(&user).Error
	case "gitea":
		err = db.Where("gitea_id = ?", id).First(&user).Error
	case "openid-connect":
		err = db.Where("oidc_id = ?", id).First(&user).Error
	}

	return user, err
}

func (user *User) Create() error {
	return db.Create(&user).Error
}

func (user *User) Update() error {
	return db.Save(&user).Error
}

func (user *User) Delete() error {
	return db.Delete(&user).Error
}

func (user *User) SetAdmin() error {
	return db.Model(&user).Update("is_admin", true).Error
}

func (user *User) HasLiked(gist *Gist) (bool, error) {
	association := db.Model(&gist).Where("user_id = ?", user.ID).Association("Likes")
	if association.Error != nil {
		return false, association.Error
	}

	if association.Count() == 0 {
		return false, nil
	}
	return true, nil
}

func (user *User) DeleteProviderID(provider string) error {
	providerIDFields := map[string]string{
		"github":         "github_id",
		"gitlab":         "gitlab_id",
		"gitea":          "gitea_id",
		"openid-connect": "oidc_id",
	}

	if providerIDField, ok := providerIDFields[provider]; ok {
		query := db.Model(&user).Update(providerIDField, nil)
		// Only clear the avatar when it came from the provider, not when the
		// user has uploaded their own.
		if !user.HasUploadedAvatar() {
			query = query.Update("avatar_url", nil)
		}
		return query.Error
	}

	return nil
}

func (user *User) HasMFA() (bool, bool, error) {
	var webauthn bool
	var totp bool
	err := db.Model(&WebAuthnCredential{}).Select("count(*) > 0").Where("user_id = ?", user.ID).Find(&webauthn).Error
	if err != nil {
		return false, false, err
	}

	err = db.Model(&TOTP{}).Select("count(*) > 0").Where("user_id = ?", user.ID).Find(&totp).Error

	return webauthn, totp, err
}

func (user *User) GetStyle() *UserStyleDTO {
	style := new(UserStyleDTO)
	err := json.Unmarshal([]byte(user.StylePreferences), style)
	if err != nil {
		return nil
	}
	return style
}

// HasUploadedAvatar reports whether the user's AvatarURL refers to a manually
// uploaded avatar (a bare filename) rather than an absolute OAuth provider URL.
func (user *User) HasUploadedAvatar() bool {
	return user.AvatarURL != "" && !strings.Contains(user.AvatarURL, "://")
}

// CanChangeEmail reports whether the user may set a new email. When
// disable-change-username-email is on, only an account without an email can:
// LDAP and the registration form create accounts without one, and nobody else
// can fill it in for the user.
func (user *User) CanChangeEmail() bool {
	return !config.C.DisableChangeUsernameEmail || user.Email == ""
}

// -- DTO -- //

type UserDTO struct {
	Username string `form:"username" validate:"required,max=24,alphanumdash,notreserved"`
	Password string `form:"password" validate:"required"`
}

type OAuthRegisterDTO struct {
	Username string `form:"username" validate:"required,max=24,alphanumdashunder,notreserved"`
	Email    string `form:"email" validate:"omitempty,email"`
}

func (dto *UserDTO) ToUser() *User {
	return &User{
		Username: dto.Username,
		Password: dto.Password,
	}
}

type UserUsernameDTO struct {
	Username string `form:"username" validate:"required,max=24,alphanumdash,notreserved"`
}

type UserStyleDTO struct {
	SoftWrap         bool   `form:"softwrap" json:"soft_wrap"`
	ThemeColor       string `form:"themecolor" json:"theme_color" validate:"omitempty,themecolor"`
	RemovedLineColor string `form:"removedlinecolor" json:"removed_line_color" validate:"min=0,max=7"`
	AddedLineColor   string `form:"addedlinecolor" json:"added_line_color" validate:"min=0,max=7"`
	GitLineColor     string `form:"gitlinecolor" json:"git_line_color" validate:"min=0,max=7"`
	Theme            string `form:"theme" json:"theme" validate:"oneof=light dark auto"`
	DefaultSort      string `form:"defaultsort" json:"default_sort" validate:"omitempty,oneof=created updated"`
	DefaultOrder     string `form:"defaultorder" json:"default_order" validate:"omitempty,oneof=asc desc"`
}

func (dto *UserStyleDTO) ToJson() string {
	data, err := json.Marshal(dto)
	if err != nil {
		return "{}"
	}
	return string(data)
}
