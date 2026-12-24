package tui

// VisibleWidth is the number of terminal columns s takes, ignoring SGR
// escapes (for callers outside the package that lay out their own lines).
func VisibleWidth(s string) int { return visible(s) }

// TruncatePlain cuts plain text (no escapes) to n columns, ending with …
// when it had to cut.
func TruncatePlain(s string, n int) string { return truncate(s, n) }
