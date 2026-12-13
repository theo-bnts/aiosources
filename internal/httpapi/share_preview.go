package httpapi

import "html"

func sharePreviewOrigin(value string) string {
	return html.EscapeString(configuredOrigin(value))
}
