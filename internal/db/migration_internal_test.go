package db

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/config"
)

type gistURLRow struct {
	ID            uint
	URL           *string
	URLNormalized *string
	UpdatedAt     int64
}

func gistURLRows(t *testing.T) []gistURLRow {
	var rows []gistURLRow
	require.NoError(t, db.Model(&Gist{}).Order("id").Find(&rows).Error)
	return rows
}

func setMigrationVersion(t *testing.T, version uint) {
	require.NoError(t, db.Model(&MigrationVersion{}).Where("1 = 1").Update("version", version).Error)
}

// TestUniqueGistURLsMigration - v5 on an instance holding gists without a custom
// URL (stored as empty or NULL), custom URLs duplicated for a user, in the
// same case or not, and custom URLs too long for the index
func TestUniqueGistURLsMigration(t *testing.T) {
	require.NoError(t, config.InitConfig("", io.Discard))
	config.C.OpengistHome = t.TempDir()
	require.NoError(t, Setup("opengist.db"))
	t.Cleanup(func() { _ = Close() })

	thomas := &User{Username: "thomas"}
	require.NoError(t, thomas.Create())
	alice := &User{Username: "alice"}
	require.NoError(t, alice.Create())

	// Back to version 4: no index, and the values the previous versions stored
	require.NoError(t, db.Exec("DROP INDEX "+gistURLIndex).Error)
	setMigrationVersion(t, 4)

	long := strings.Repeat("a", 32)
	// Created by pushes: the index holds the first MaxIndexedGistURLLength
	// characters at most, which these two share
	tooLong := strings.Repeat("l", MaxIndexedGistURLLength)
	longest := strings.Repeat("m", MaxIndexedGistURLLength)
	for i, g := range []struct {
		userID          uint
		url, normalized any
	}{
		{thomas.ID, "", ""},                       // 1: no custom URL, as BeforeSave stored it
		{thomas.ID, "", nil},                      // 2: no custom URL, never normalized
		{thomas.ID, nil, nil},                     // 3: inserted without a URL
		{thomas.ID, "foo", "foo"},                 // 4: the oldest one keeps its URL
		{thomas.ID, "FOO", "foo"},                 // 5: duplicate in another case
		{thomas.ID, "foo-1", "foo-1"},             // 6: takes the first suffix
		{thomas.ID, "Foo", "Foo"},                 // 7: duplicate once lowercased
		{thomas.ID, long, long},                   // 8
		{thomas.ID, strings.ToUpper(long), long},  // 9: suffixed within 32 characters
		{alice.ID, "foo", "foo"},                  // 10: another user's URL
		{thomas.ID, tooLong + "x", tooLong + "x"}, // 11: too long for the index
		{thomas.ID, tooLong + "Y", tooLong + "y"}, // 12: too long, same indexed prefix as 11
		{thomas.ID, longest, longest},             // 13: the longest URL the index holds
	} {
		require.NoError(t, db.Exec(
			"INSERT INTO gists (id, uuid, user_id, url, url_normalized, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
			i+1, fmt.Sprintf("uuid%d", i+1), g.userID, g.url, g.normalized, 1000+i,
		).Error)
	}

	require.NoError(t, applyAllMigrations(SQLite))

	var version MigrationVersion
	require.NoError(t, db.First(&version).Error)
	require.EqualValues(t, 6, version.Version)
	require.True(t, db.Migrator().HasIndex(&Gist{}, gistURLIndex))

	str := func(s string) *string { return &s }
	renamed := strings.ToUpper(long)[:30] + "-1"
	shortened := strings.Repeat("l", 30)
	expected := []gistURLRow{
		{1, str(""), nil, 1000},
		{2, str(""), nil, 1001},
		{3, nil, nil, 1002},
		{4, str("foo"), str("foo"), 1003},
		{5, str("FOO-2"), str("foo-2"), 1004},
		{6, str("foo-1"), str("foo-1"), 1005},
		{7, str("Foo-3"), str("foo-3"), 1006},
		{8, str(long), str(long), 1007},
		{9, str(renamed), str(strings.ToLower(renamed)), 1008},
		{10, str("foo"), str("foo"), 1009},
		{11, str(shortened + "-1"), str(shortened + "-1"), 1010},
		{12, str(shortened + "-2"), str(shortened + "-2"), 1011},
		{13, str(longest), str(longest), 1012},
	}
	require.Equal(t, expected, gistURLRows(t))

	// Running it again changes nothing
	setMigrationVersion(t, 4)
	require.NoError(t, applyAllMigrations(SQLite))
	require.Equal(t, expected, gistURLRows(t))
	require.True(t, db.Migrator().HasIndex(&Gist{}, gistURLIndex))

	// The index compares the URLs of a user whatever their case, and ignores
	// the gists without one
	err := (&Gist{Uuid: "uuid21", UserID: thomas.ID, URL: "fOO-1"}).Create()
	require.True(t, IsUniqueConstraintViolation(err), err)
	require.NoError(t, (&Gist{Uuid: "uuid22", UserID: alice.ID, URL: "FOO-1"}).Create())
	require.NoError(t, (&Gist{Uuid: "uuid23", UserID: thomas.ID}).Create())
	require.NoError(t, (&Gist{Uuid: "uuid24", UserID: thomas.ID}).Create())
}

// TestGistURLIndexRecreated - the tables recreated after v5 get its index back,
// as on postgres and mysql in tests, where TruncateDatabase keeps the migration
// version
func TestGistURLIndexRecreated(t *testing.T) {
	require.NoError(t, config.InitConfig("", io.Discard))
	config.C.OpengistHome = t.TempDir()
	require.NoError(t, Setup("opengist.db"))
	t.Cleanup(func() { _ = Close() })

	require.NoError(t, TruncateDatabase())
	require.NoError(t, Close())
	require.NoError(t, Setup("opengist.db"))
	require.True(t, db.Migrator().HasIndex(&Gist{}, gistURLIndex))

	thomas := &User{Username: "thomas"}
	require.NoError(t, thomas.Create())
	require.NoError(t, (&Gist{Uuid: "uuid1", UserID: thomas.ID, URL: "foo"}).Create())
	err := (&Gist{Uuid: "uuid2", UserID: thomas.ID, URL: "FOO"}).Create()
	require.True(t, IsUniqueConstraintViolation(err), err)
}

// TestLowercaseEmailsMigration - v6 on an instance holding emails stored as an
// OAuth provider sent them
func TestLowercaseEmailsMigration(t *testing.T) {
	require.NoError(t, config.InitConfig("", io.Discard))
	config.C.OpengistHome = t.TempDir()
	require.NoError(t, Setup("opengist.db"))
	t.Cleanup(func() { _ = Close() })
	setMigrationVersion(t, 5)

	for i, email := range []any{"John.Doe@Example.com", "jane@example.com", "\u00c9LODIE@example.com", "", nil} {
		name := fmt.Sprintf("user%d", i+1)
		require.NoError(t, db.Exec(
			"INSERT INTO users (id, username, username_normalized, email) VALUES (?, ?, ?, ?)", i+1, name, name, email,
		).Error)
	}

	require.NoError(t, applyAllMigrations(SQLite))

	var users []User
	require.NoError(t, db.Order("id").Find(&users).Error)
	var emails []string
	for _, user := range users {
		emails = append(emails, user.Email)
	}
	require.Equal(t, []string{"john.doe@example.com", "jane@example.com", "\u00e9lodie@example.com", "", ""}, emails)

	// Found from the lowercased email of a commit
	found, err := GetUsersFromEmails(map[string]struct{}{"john.doe@example.com": {}})
	require.NoError(t, err)
	require.Contains(t, found, "john.doe@example.com")
}
