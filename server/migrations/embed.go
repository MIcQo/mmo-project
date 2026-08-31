// Package migrations embeds the SQL schema files. It lives beside the .sql
// files because go:embed patterns cannot traverse parent directories.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
