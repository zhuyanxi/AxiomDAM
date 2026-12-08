package nativeui

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The window's look, as package-level style bundles made once. Each is a
// value shared by the elements that use it; later attributes win.
var (
	styleRoot = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Direction(s.Vertical),
		s.Background(s.Palette.Background))

	styleTopBar = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12),
		s.Padding(10, 16), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border))

	styleSidebar = s.Of(s.Width(226), s.NoShrink(true), s.Direction(s.Vertical),
		s.Background(s.Palette.Surface), s.BorderWidth(s.Pad(0, 1, 0, 0)), s.BorderColor(s.Palette.Border))

	styleSidebarHead = s.Of(s.Padding(16, 16, 8), s.Gap(2))
	styleBrand       = s.Of(s.FontSize(17), s.FontWeight(s.Bold))
	styleBrandMuted  = s.Of(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted))
	styleSidebarSub  = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	styleSidebarNav  = s.Of(s.Grow(1), s.Padding(0, 8))
	styleSidebarFoot = s.Of(s.Padding(12, 16), s.Gap(4), s.BorderWidth(s.Pad(1, 0, 0, 0)),
		s.BorderColor(s.Palette.Border))

	styleWorkspace = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
		s.Padding(10, 12), s.Radius(10), s.Background(s.Palette.SurfaceHover))
	styleAvatar = s.Of(s.Width(28), s.Height(28), s.Radius(14), s.Background(s.Palette.Accent),
		s.Align(s.Center), s.Justify(s.Center))
	styleAvatarText = s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.AccentText))

	styleMain = s.Of(s.Grow(1), s.MinWidth(0), s.Direction(s.Vertical))

	styleHeading = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.Padding(16, 20, 6))
	styleEyebrow = s.Of(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted),
		s.NoWrap(true))
	styleTitle      = s.Of(s.FontSize(26), s.FontWeight(s.Bold), s.SingleLine(true))
	styleSubtle     = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	styleMono       = s.Of(s.Font("monospace"), s.FontSize(12))
	styleMuted      = s.Of(s.TextColor(s.Palette.TextMuted))
	styleSmall      = s.Of(s.FontSize(12))
	styleSmallMuted = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	styleBold       = s.Of(s.FontWeight(s.Bold))

	styleFilters = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
		s.Padding(6, 20), s.Wrap(true))
	styleFilterField = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6))

	styleContent = s.Of(s.Grow(1), s.MinHeight(0), s.Direction(s.Vertical), s.Padding(6, 20, 8))

	styleCard = s.Of(s.Direction(s.Vertical), s.Gap(6), s.Padding(8), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))

	styleCardChosen = s.Of(styleCard, s.BorderWidth(2), s.BorderColor(s.Palette.Accent))

	styleThumbBox = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Radius(8),
		s.Overflow(s.Clip), s.Background(s.Palette.SurfaceHover), s.Align(s.Center),
		s.Justify(s.Center))

	styleCardTitle = s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true))
	styleCardMeta  = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))

	styleStatusBar = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(14),
		s.Padding(6, 16), s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.Surface))

	styleBanner = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(8, 12), s.Radius(8), s.Background(s.Palette.SurfaceHover),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border))

	styleBannerError = s.Of(styleBanner, s.BorderColor(s.Palette.Danger))
	styleBannerWarn  = s.Of(styleBanner, s.BorderColor(s.Palette.Warning))

	stylePager = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
		s.Padding(8, 0, 10))

	styleRow = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
		s.Padding(6, 8), s.Radius(8))

	styleRowChosen = s.Of(styleRow, s.Background(s.Palette.Selection))

	styleToolbarButton = s.Of(s.Radius(8))

	styleSectionHead = s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted),
		s.Padding(8, 12, 4))

	styleDropZone = s.Of(s.Direction(s.Vertical), s.Gap(8), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(40), s.Radius(12), s.BorderWidth(2), s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.Surface))

	styleDropOver = s.Of(styleDropZone, s.BorderColor(s.Palette.Accent), s.Background(s.Palette.SurfaceHover))

	stylePanel = s.Of(s.Width(380), s.NoShrink(true), s.Direction(s.Vertical),
		s.Background(s.Palette.Surface), s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border))

	stylePanelHead = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(12, 14),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border))

	stylePanelBody = s.Of(s.Grow(1), s.MinHeight(0), s.Padding(12, 14), s.Gap(10))

	styleFieldLabel = s.Of(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted))

	styleFormField = s.Of(s.Direction(s.Vertical), s.Gap(4))

	styleDialogBody = s.Of(s.Gap(12), s.Padding(16, 20))

	styleDialogFooter = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Justify(s.End), s.Padding(12, 20), s.BorderWidth(s.Pad(1, 0, 0, 0)),
		s.BorderColor(s.Palette.Border))

	styleTag = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(2),
		s.Padding(2, 8), s.Radius(6), s.Background(s.Palette.SurfaceHover), s.FontSize(12))

	styleEmpty = s.Of(s.Direction(s.Vertical), s.Gap(10), s.Align(s.Center), s.Justify(s.Center),
		s.Grow(1), s.Padding(40))
)

// sizedIcon shows an icon at a size in DIPs.
func sizedIcon(svg *ui.SVG, size float32) ui.Element {
	return ui.Icon(svg).Style(s.Width(size), s.Height(size))
}

// icon makes a small stroke icon, in the style of the workbench's icons.
func icon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

var (
	iconAll          = icon(`<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>`)
	iconStar         = icon(`<path d="M12 2.5l2.9 6 6.6.9-4.8 4.6 1.2 6.5-5.9-3.1-5.9 3.1 1.2-6.5L2.5 9.4l6.6-.9z"/>`)
	iconLink         = icon(`<path d="M10 13a5 5 0 007.5.5l3-3a5 5 0 00-7-7l-1.7 1.7"/><path d="M14 11a5 5 0 00-7.5-.5l-3 3a5 5 0 007 7l1.7-1.7"/>`)
	iconTrash        = icon(`<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M5 6l1 15h12l1-15"/><path d="M10 11v6M14 11v6"/>`)
	iconImage        = icon(`<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="9" cy="9" r="2"/><path d="M21 15l-5-5L5 21"/>`)
	iconVideo        = icon(`<rect x="2" y="5" width="14" height="14" rx="2"/><path d="M16 10l6-3v10l-6-3z"/>`)
	iconAudio        = icon(`<path d="M9 18V6l10-2v12"/><circle cx="6" cy="18" r="3"/><circle cx="16" cy="16" r="3"/>`)
	iconDesign       = icon(`<path d="M12 2l9 5v10l-9 5-9-5V7z"/><path d="M12 22V12"/><path d="M3 7l9 5 9-5"/>`)
	iconDocument     = icon(`<path d="M14 2H6a2 2 0 00-2 2v16a2 2 0 002 2h12a2 2 0 002-2V8z"/><path d="M14 2v6h6"/><path d="M8 13h8M8 17h6"/>`)
	iconArchive      = icon(`<rect x="3" y="3" width="18" height="5" rx="1"/><path d="M5 8v12a1 1 0 001 1h12a1 1 0 001-1V8"/><path d="M10 12h4"/>`)
	iconOther        = icon(`<path d="M14 2H6a2 2 0 00-2 2v16a2 2 0 002 2h12a2 2 0 002-2V8z"/><path d="M14 2v6h6"/>`)
	iconFolder       = icon(`<path d="M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v9a2 2 0 01-2 2H5a2 2 0 01-2-2z"/>`)
	iconTag          = icon(`<path d="M20.6 13.4L12 22l-9-9V3h10l7.6 7.6a2 2 0 010 2.8z"/><circle cx="7.5" cy="7.5" r="1.5"/>`)
	iconSettings     = icon(`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 00.3 1.9l.1.1a2 2 0 11-2.8 2.8l-.1-.1a1.7 1.7 0 00-1.9-.3 1.7 1.7 0 00-1 1.5V21a2 2 0 11-4 0v-.1a1.7 1.7 0 00-1-1.5 1.7 1.7 0 00-1.9.3l-.1.1a2 2 0 11-2.8-2.8l.1-.1a1.7 1.7 0 00.3-1.9 1.7 1.7 0 00-1.5-1H3a2 2 0 110-4h.1a1.7 1.7 0 001.5-1 1.7 1.7 0 00-.3-1.9l-.1-.1a2 2 0 112.8-2.8l.1.1a1.7 1.7 0 001.9.3H9a1.7 1.7 0 001-1.5V3a2 2 0 114 0v.1a1.7 1.7 0 001 1.5 1.7 1.7 0 001.9-.3l.1-.1a2 2 0 112.8 2.8l-.1.1a1.7 1.7 0 00-.3 1.9V9a1.7 1.7 0 001.5 1H21a2 2 0 110 4h-.1a1.7 1.7 0 00-1.5 1z"/>`)
	iconPlus         = icon(`<path d="M12 5v14M5 12h14"/>`)
	iconX            = icon(`<path d="M18 6L6 18M6 6l12 12"/>`)
	iconUpload       = icon(`<path d="M21 15v4a2 2 0 01-2 2H5a2 2 0 01-2-2v-4"/><path d="M7 9l5-5 5 5"/><path d="M12 4v12"/>`)
	iconDownload     = icon(`<path d="M21 15v4a2 2 0 01-2 2H5a2 2 0 01-2-2v-4"/><path d="M7 11l5 5 5-5"/><path d="M12 16V4"/>`)
	iconRefresh      = icon(`<path d="M21 12a9 9 0 11-2.7-6.4"/><path d="M21 3v6h-6"/>`)
	iconChevronLeft  = icon(`<path d="M15 18l-6-6 6-6"/>`)
	iconChevronRight = icon(`<path d="M9 18l6-6-6-6"/>`)
	iconSearch       = icon(`<circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/>`)
	iconCheck        = icon(`<path d="M20 6L9 17l-5-5"/>`)
	iconFolderOpen   = icon(`<path d="M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v1"/><path d="M3 9h18l-2 10a2 2 0 01-2 2H5a2 2 0 01-2-2z"/>`)
	iconInfo         = icon(`<circle cx="12" cy="12" r="9"/><path d="M12 8h.01M11 12h1v5h1"/>`)
)

// kindIcon returns the icon of a file kind.
func kindIcon(kind string) *ui.SVG {
	switch kind {
	case "image":
		return iconImage
	case "video":
		return iconVideo
	case "audio":
		return iconAudio
	case "design":
		return iconDesign
	case "document":
		return iconDocument
	case "archive":
		return iconArchive
	default:
		return iconOther
	}
}

// sectionIcon returns the icon of a library section.
func sectionIcon(section string) *ui.SVG {
	switch section {
	case "favorites":
		return iconStar
	case "shared":
		return iconLink
	case "trash":
		return iconTrash
	default:
		return iconAll
	}
}

// formatBytes formats a byte count as the workbench does: 0 B, 1.2 KB, 34 MB.
func formatBytes(bytes int64) string {
	if !(bytes > 0) {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	value := float64(bytes)
	index := 0
	for value >= 1024 && index < len(units)-1 {
		value /= 1024
		index++
	}
	if index > 0 && value < 10 {
		return fmt.Sprintf("%.1f %s", value, units[index])
	}
	return fmt.Sprintf("%.0f %s", value, units[index])
}

// formatPercent formats a percentage with one decimal.
func formatPercent(value float64) string {
	return fmt.Sprintf("%.1f%%", value)
}

// formatDate formats a time as 2 Jan 2006, as the workbench does.
func formatDate(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2 Jan 2006")
}

// extension returns the uppercased file extension, as the cards show it.
func extension(filename string) string {
	ext := strings.TrimPrefix(filepath.Ext(filename), ".")
	if ext == "" {
		return "FILE"
	}
	if len(ext) > 8 {
		ext = ext[:8]
	}
	return strings.ToUpper(ext)
}

// shortHash shortens a checksum for display.
func shortHash(hash string) string {
	if len(hash) > 16 {
		return hash[:16] + "…"
	}
	return hash
}

// plural returns "1 asset" or "2 assets", for counts read in running text.
func plural(count int, one, many string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", count, many)
}

// assetTitle is the title a page shows for an asset, falling back to the
// file name when the title is empty.
func assetTitle(title, filename string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return filename
}

// pageCount returns how many pages a total makes with pageSize rows each.
func pageCount(total, pageSize int) int {
	if total <= 0 || pageSize <= 0 {
		return 1
	}
	return int(math.Max(1, math.Ceil(float64(total)/float64(pageSize))))
}
