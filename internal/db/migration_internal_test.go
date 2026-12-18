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
// URL (stored as empty or NULL) and custom URLs duplicated for a user, in the
// same case or not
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
	for i, g := range []struct {
		userID          uint
		url, normalized any
	}{
		{thomas.ID, "", ""},                      // 1: no custom URL, as BeforeSave stored it
		{thomas.ID, "", nil},                     // 2: no custom URL, never normalized
		{thomas.ID, nil, nil},                    // 3: inserted without a URL
		{thomas.ID, "foo", "foo"},                // 4: the oldest one keeps its URL
		{thomas.ID, "FOO", "foo"},                // 5: duplicate in another case
		{thomas.ID, "foo-1", "foo-1"},            // 6: takes the first suffix
		{thomas.ID, "Foo", "Foo"},                // 7: duplicate once lowercased
		{thomas.ID, long, long},                  // 8
		{thomas.ID, strings.ToUpper(long), long}, // 9: suffixed within 32 characters
		{alice.ID, "foo", "foo"},                 // 10: another user's URL
	} {
		require.NoError(t, db.Exec(
			"INSERT INTO gists (id, uuid, user_id, url, url_normalized, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
			i+1, fmt.Sprintf("uuid%d", i+1), g.userID, g.url, g.normalized, 1000+i,
		).Error)
	}

	require.NoError(t, applyAllMigrations(SQLite))

	var version MigrationVersion
	require.NoError(t, db.First(&version).Error)
	require.EqualValues(t, 5, version.Version)
	require.True(t, db.Migrator().HasIndex(&Gist{}, gistURLIndex))

	str := func(s string) *string { return &s }
	renamed := strings.ToUpper(long)[:30] + "-1"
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
	}
	require.Equal(t, expected, gistURLRows(t))

	// Running it again changes nothing
	setMigrationVersion(t, 4)
	require.NoError(t, applyAllMigrations(SQLite))
	require.Equal(t, expected, gistURLRows(t))
	require.True(t, db.Migrator().HasIndex(&Gist{}, gistURLIndex))

	// The index compares the URLs of a user whatever their case, and ignores
	// the gists without one
	err := (&Gist{Uuid: "uuid11", UserID: thomas.ID, URL: "fOO-1"}).Create()
	require.True(t, IsUniqueConstraintViolation(err), err)
	require.NoError(t, (&Gist{Uuid: "uuid12", UserID: alice.ID, URL: "FOO-1"}).Create())
	require.NoError(t, (&Gist{Uuid: "uuid13", UserID: thomas.ID}).Create())
	require.NoError(t, (&Gist{Uuid: "uuid14", UserID: thomas.ID}).Create())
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
