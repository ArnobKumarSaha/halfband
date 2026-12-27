package web

import (
	"fmt"
	"html/template"
)

var iconPaths = map[string]string{
	"today":     `<path d="M4 6.5h16v13H4zM4 10.5h16M8.5 4v4M15.5 4v4M9 15l2 2 4-4"/>`,
	"review":    `<path d="M3 10h13v10H3zM6 7h13v10M9 4h12v10"/>`,
	"practice":  `<path d="M4 20V4M4 20h16M8 16v-4M12 16V8M16 16v-6"/>`,
	"errors":    `<circle cx="12" cy="12" r="8.5"/><path d="M9 9l6 6M15 9l-6 6"/>`,
	"library":   `<path d="M5 4h4v16H5zM9 4h4v16H9zM14.2 5.2l3.8-1 3.6 15-3.8 1z"/>`,
	"rules":     `<path d="M3 8h18v8H3zM7 8v4M11 8v3M15 8v4M19 8v3"/>`,
	"marking":   `<path d="M6 3h8l4 4v5M6 3v18h5M14 3v4h4M13.5 21l1-3.5 5-5 2.5 2.5-5 5z"/>`,
	"settings":  `<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>`,
	"about":     `<circle cx="12" cy="12" r="8.5"/><path d="M12 11v5M12 7.8v.2"/>`,
	"logout":    `<path d="M10 4H5v16h5M14 8l4 4-4 4M18 12H9"/>`,
	"more":      `<path d="M5 12h.01M12 12h.01M19 12h.01" stroke-width="3"/>`,
	"plus":      `<path d="M12 5v14M5 12h14"/>`,
	"listening": `<path d="M4 16v-4a8 8 0 0 1 16 0v4M4 14h3v6H5.5A1.5 1.5 0 0 1 4 18.5zM20 14h-3v6h1.5a1.5 1.5 0 0 0 1.5-1.5z"/>`,
	"reading":   `<path d="M12 6.5C10 5 7 4.5 3 4.5v13.5c4 0 7 .5 9 2 2-1.5 5-2 9-2V4.5c-4 0-7 .5-9 2zM12 6.5V20"/>`,
	"writing":   `<path d="M4 20l1.2-4.700L16.5 4l3.5 3.5L8.700 18.800zM14 6.5l3.5 3.5"/>`,
	"speaking":  `<path d="M9 6a3 3 0 0 1 6 0v5a3 3 0 0 1-6 0zM5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21M9 21h6"/>`,
	"again":     `<path d="M5 12a7 7 0 1 0 2.2-5.100L4.5 9.5M4.5 4.5v5h5"/>`,
	"check":     `<path d="M5 12.5l4.5 4.5L19 7.5"/>`,
	"search":    `<circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.5 4.5"/>`,
	"next":      `<path d="M9 5l7 7-7 7"/>`,
	"prev":      `<path d="M15 5l-7 7 7 7"/>`,
	"copy":      `<path d="M9 9h11v11H9zM15 9V4H4v11h5"/>`,
	"download":  `<path d="M12 4v11M7.5 11l4.5 4.5 4.5-4.5M5 20h14"/>`,
	"flag":      `<path d="M6 21V4h12l-3 4 3 4H6"/>`,
	"key":       `<circle cx="8" cy="15" r="4"/><path d="M11 12l8.5-8.5M16 7l3 3"/>`,
	"alert":     `<path d="M12 4l9 16H3zM12 10v4.5M12 17.300v.2"/>`,
}

func icon(name string) (template.HTML, error) {
	paths, ok := iconPaths[name]
	if !ok {
		return "", fmt.Errorf("no icon named %q", name)
	}
	return template.HTML(`<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">` + paths + `</svg>`), nil
}
