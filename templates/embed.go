// Package templates holds HTML templates compiled into the binary.
package templates

import "embed"

//go:embed invoices
var FS embed.FS
