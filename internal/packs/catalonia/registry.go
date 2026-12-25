// Package catalonia contains the municipal catalog of the full distribution.
package catalonia

import "embed"

//go:embed *.json
var Files embed.FS
