package main

import (
	"html"
	"strings"
	"time"
)

// renderPage is a placeholder that Task 9 replaces with the real panel.
func renderPage(st *State, cfg pluginConfig, now time.Time) []byte {
	var b strings.Builder
	b.WriteString("<!doctype html><meta charset=utf-8><title>Device Invites</title><ul>")
	for _, s := range summaries(st, now) {
		b.WriteString("<li>" + html.EscapeString(s.Device.Name) + " - " + html.EscapeString(s.Status) + "</li>")
	}
	b.WriteString("</ul>")
	return []byte(b.String())
}
