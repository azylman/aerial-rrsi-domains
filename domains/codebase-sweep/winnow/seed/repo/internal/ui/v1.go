package ui

// RenderV1Header renders the legacy v1 page header.
func RenderV1Header(title string) string {
	return "<header>" + title + "</header>"
}

// RenderV1Body renders the legacy v1 page body.
func RenderV1Body(body string) string {
	return "<main>" + body + "</main>"
}

// RenderV1Footer renders the legacy v1 page footer.
func RenderV1Footer(copy string) string {
	return "<footer>" + copy + "</footer>"
}
