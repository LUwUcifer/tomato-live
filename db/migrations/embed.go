// Package migrations embeds the SQL files so the app can apply them.
package migrations

import "embed"

//go:embed *.up.sql
var Files embed.FS
