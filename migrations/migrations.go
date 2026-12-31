// Package migrations contains the approval schema.
package migrations

import "embed"

// Files contains goose migrations.
//
//go:embed *.sql
var Files embed.FS
