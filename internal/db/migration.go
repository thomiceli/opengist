package db

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

type MigrationVersion struct {
	ID      uint `gorm:"primaryKey"`
	Version uint
}

func applyMigrations(dbInfo *databaseInfo) error {
	switch dbInfo.Type {
	case SQLite, PostgreSQL, MySQL:
		return applyAllMigrations(dbInfo.Type)
	default:
		return fmt.Errorf("unknown database type: %s", dbInfo.Type)
	}
}
func applyAllMigrations(dbType databaseType) error {
	if err := db.AutoMigrate(&MigrationVersion{}); err != nil {
		log.Fatal().Err(err).Msg("Error creating migration version table")
		return err
	}

	var currentVersion MigrationVersion
	db.First(&currentVersion)
	migrations := []struct {
		Version uint
		DBTypes []databaseType // nil = all types
		Func    func(*gorm.DB) error
	}{
		{1, []databaseType{SQLite}, v1_modifyConstraintToSSHKeys},
		{2, []databaseType{SQLite}, v2_lowercaseEmails},
		{3, nil, v3_normalizedColumns},
		{4, nil, v4_gistCommentsCount},
		{5, nil, v5_uniqueGistURLs},
		{6, nil, v6_lowercaseEmails},
	}

	for _, m := range migrations {
		if m.Version <= currentVersion.Version {
			continue
		}
		// Skip migrations not intended for this DB type
		if len(m.DBTypes) > 0 {
			applicable := false
			for _, t := range m.DBTypes {
				if t == dbType {
					applicable = true
					break
				}
			}
			if !applicable {
				// Advance version so we don't retry on next startup
				currentVersion.Version = m.Version
				db.Save(&currentVersion)
				continue
			}
		}

		tx := db.Begin()
		if err := tx.Error; err != nil {
			log.Fatal().Err(err).Msg("Error starting transaction")
			return err
		}
		if err := m.Func(tx); err != nil {
			tx.Rollback()
			log.Fatal().Err(err).Msg(fmt.Sprintf("Error applying migration %d:", m.Version))
			return err
		}

		if err := tx.Commit().Error; err != nil {
			log.Fatal().Err(err).Msg(fmt.Sprintf("Error committing migration %d:", m.Version))
			return err
		}

		currentVersion.Version = m.Version
		db.Save(&currentVersion)
		log.Info().Msg(fmt.Sprintf("Migration %d applied successfully", m.Version))
	}

	return nil
}

// Modify the constraint on the ssh_keys table to use ON DELETE CASCADE
func v1_modifyConstraintToSSHKeys(tx *gorm.DB) error {
	createSQL := `
	CREATE TABLE ssh_keys_temp (
		id integer primary key,
		title text,
		content text,
		sha text,
		created_at integer,
		last_used_at integer,
		user_id integer
		constraint fk_users_ssh_keys references users(id) on update cascade on delete cascade
	);
	`

	if err := tx.Exec(createSQL).Error; err != nil {
		return err
	}
	// Copy data from the old table to the new table
	copySQL := `INSERT INTO ssh_keys_temp SELECT * FROM ssh_keys;`
	if err := tx.Exec(copySQL).Error; err != nil {
		return err
	}

	// Drop the old table
	dropSQL := `DROP TABLE ssh_keys;`
	if err := tx.Exec(dropSQL).Error; err != nil {
		return err
	}

	// Rename the new table to the original table name
	renameSQL := `ALTER TABLE ssh_keys_temp RENAME TO ssh_keys;`
	return tx.Exec(renameSQL).Error
}
func v2_lowercaseEmails(tx *gorm.DB) error {
	// Copy the lowercase emails into the new column
	copySQL := `UPDATE users SET email = lower(email);`
	return tx.Exec(copySQL).Error
}
func v3_normalizedColumns(tx *gorm.DB) error {
	if err := tx.Model(&User{}).Where("username_normalized = '' OR username_normalized IS NULL").
		Updates(map[string]interface{}{"username_normalized": gorm.Expr("LOWER(username)")}).Error; err != nil {
		return err
	}
	return tx.Model(&Gist{}).Where("url_normalized = '' OR url_normalized IS NULL").
		Updates(map[string]interface{}{"url_normalized": gorm.Expr("LOWER(url)")}).Error
}

// Set the comments counter of the gists created before comments, which
// AutoMigrate added as NULL, so that it can be incremented
func v4_gistCommentsCount(tx *gorm.DB) error {
	return tx.Model(&Gist{}).Where("nb_comments IS NULL").
		UpdateColumn("nb_comments", 0).Error
}

// Make the custom URLs unique per user, compared on their lowercased form as
// GetGist does, and enforce it with gistURLIndex. It can run again: MySQL
// commits the renames before creating the index.
func v5_uniqueGistURLs(tx *gorm.DB) error {
	// url_normalized is NULL without a custom URL instead of empty, and the URL
	// lowercased by Go otherwise, as BeforeSave and GetGist do
	if err := tx.Model(&Gist{}).
		Where("(url = '' OR url IS NULL) AND url_normalized IS NOT NULL").
		UpdateColumn("url_normalized", nil).Error; err != nil {
		return err
	}
	var withURL []Gist
	if err := tx.Select("id", "user_id", "url", "url_normalized").
		Where("url <> '' AND url IS NOT NULL").
		Order("id").Find(&withURL).Error; err != nil {
		return err
	}
	var tooLong []Gist
	for _, gist := range withURL {
		normalized := strings.ToLower(gist.URL)
		if utf8.RuneCountInString(normalized) > MaxIndexedGistURLLength {
			tooLong = append(tooLong, gist)
		}
		if gist.URLNormalized != nil && *gist.URLNormalized == normalized {
			continue
		}
		if err := tx.Model(&Gist{}).Where("id = ?", gist.ID).
			UpdateColumn("url_normalized", normalized).Error; err != nil {
			return err
		}
	}

	// A gist created by a push takes the pushed name as its URL, whatever its
	// length. The index can't hold the longer ones, and creating it would fail,
	// so they get the first free <url>-<n> too.
	for _, gist := range tooLong {
		if err := renameGistURL(tx, gist.ID, gist.UserID, gist.URL); err != nil {
			return err
		}
	}

	// The oldest gist of each set of duplicates keeps its URL, and the others
	// get the first free <url>-<n>. The database groups them as the index will
	// compare them (MySQL collations also ignore accents).
	var duplicates []struct {
		UserID        uint
		URLNormalized string
	}
	if err := tx.Model(&Gist{}).Select("user_id, url_normalized").
		Where("url_normalized IS NOT NULL").
		Group("user_id, url_normalized").Having("COUNT(*) > 1").
		Order("user_id, url_normalized").
		Find(&duplicates).Error; err != nil {
		return err
	}
	for _, duplicate := range duplicates {
		var gists []Gist
		if err := tx.Select("id", "url").
			Where("user_id = ? AND url_normalized = ?", duplicate.UserID, duplicate.URLNormalized).
			Order("id").Find(&gists).Error; err != nil {
			return err
		}
		for i := 1; i < len(gists); i++ {
			if err := renameGistURL(tx, gists[i].ID, duplicate.UserID, gists[i].URL); err != nil {
				return err
			}
		}
	}

	return ensureGistURLIndex(tx)
}

// renameGistURL gives a gist the first free <url>-<n> of its user
func renameGistURL(tx *gorm.DB, gistID, userID uint, url string) error {
	free, err := freeGistURL(tx, userID, url)
	if err != nil {
		return err
	}
	return tx.Model(&Gist{}).Where("id = ?", gistID).
		UpdateColumns(map[string]interface{}{"url": free, "url_normalized": strings.ToLower(free)}).Error
}

// freeGistURL returns url followed by the first -<n> that no gist of the user
// uses, trimming url so that the result fits the 32 characters of a custom URL
func freeGistURL(tx *gorm.DB, userID uint, url string) (string, error) {
	for n := 1; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		base := []rune(url)
		candidate := string(base[:min(len(base), 32-len(suffix))]) + suffix

		var count int64
		if err := tx.Model(&Gist{}).
			Where("user_id = ? AND url_normalized = ?", userID, strings.ToLower(candidate)).
			Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
}

// gistURLIndex makes the custom URLs unique per user. It indexes the
// lowercased URL, which is NULL for any number of gists without one. It isn't
// declared in the Gist model, as AutoMigrate would create it on startup before
// v5_uniqueGistURLs renames the duplicates of an existing instance.
const gistURLIndex = "idx_gists_user_url_normalized"

// MaxIndexedGistURLLength is the length, in characters, of the longest custom
// URL gistURLIndex holds on every database: MySQL indexes that prefix of the
// column, and Postgres refuses index entries over about 2.7 KB. Only a gist
// created by a push can get a URL longer than the 32 characters the forms and
// the API accept.
const MaxIndexedGistURLLength = 191

// ensureGistURLIndex creates gistURLIndex if it's missing
func ensureGistURLIndex(tx *gorm.DB) error {
	if tx.Migrator().HasIndex(&Gist{}, gistURLIndex) {
		return nil
	}
	column := "url_normalized"
	if DatabaseInfo.Type == MySQL {
		// url_normalized is a longtext column, which MySQL only indexes on a
		// prefix, sized as GORM sizes the indexed strings
		column = fmt.Sprintf("url_normalized(%d)", MaxIndexedGistURLLength)
	}
	return tx.Exec("CREATE UNIQUE INDEX " + gistURLIndex + " ON gists (user_id, " + column + ")").Error
}

// Lowercase the emails, as v2 did on SQLite only: accounts created from an OAuth
// provider were still stored with the email as sent by the provider. Commits are
// matched to users by lowercase email, so these users were not linked to theirs.
func v6_lowercaseEmails(tx *gorm.DB) error {
	var users []User
	if err := tx.Select("id", "email").Where("email <> ''").Find(&users).Error; err != nil {
		return err
	}
	for _, user := range users {
		// by Go, as for the commits: LOWER only handles ASCII on SQLite
		email := strings.ToLower(user.Email)
		if email == user.Email {
			continue
		}
		if err := tx.Model(&User{}).Where("id = ?", user.ID).
			UpdateColumn("email", email).Error; err != nil {
			return err
		}
	}
	return nil
}
