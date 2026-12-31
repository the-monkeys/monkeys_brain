// Package searchtext handles literal public search terms shared by the services.
package searchtext

import "strings"

var escape = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// Literal escapes a parameter for LIKE or ILIKE with ESCAPE '!'. The caller
// adds only the prefix or suffix wildcards it intends to match.
func Literal(term string) string { return escape.Replace(strings.TrimSpace(term)) }
