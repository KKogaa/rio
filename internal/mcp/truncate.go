package mcp

import "unicode/utf8"

func truncateBody(raw string, limit int) (string, bool) {
	if limit < 0 || len(raw) <= limit {
		return raw, false
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(raw[cut]) {
		cut--
	}
	return raw[:cut], true
}
