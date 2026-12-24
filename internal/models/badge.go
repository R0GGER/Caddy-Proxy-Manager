package models

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Badge is shown on the source link of a host: a text badge (empty text means
// none), a coloured dot or a Tabler icon. A dot or icon uses BadgeText as its
// tooltip. All types use BadgeDotColor as their colour; a text badge with
// BadgeLight has a light background in that colour.
type Badge struct {
	BadgeType string
	BadgeText string
	// BadgeBG and BadgeFG are the Tabler classes of text badges before they
	// used BadgeDotColor; Normalize turns them into a colour.
	BadgeBG          string
	BadgeFG          string
	BadgeStyle       string
	BadgeDotColor    string
	BadgeDotAnimated bool
	// BadgeIcon is the name of a Tabler icon without the "ti-" prefix.
	BadgeIcon  string
	BadgeLight bool
}

// Badge types.
const (
	BadgeTypeText = "text"
	BadgeTypeDot  = "dot"
	BadgeTypeIcon = "icon"
)

// Badge styles: a notification sits on the top-right corner of the link,
// an inline badge follows the link text.
const (
	BadgeNotification = "notification"
	BadgeInline       = "inline"
)

var badgeIconRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidBadgeIcon reports whether name can be a Tabler icon name.
func ValidBadgeIcon(name string) bool { return len(name) <= 64 && badgeIconRe.MatchString(name) }

// IsDot reports whether the badge is a coloured dot.
func (b Badge) IsDot() bool { return b.BadgeType == BadgeTypeDot }

// IsIcon reports whether the badge is an icon.
func (b Badge) IsIcon() bool { return b.BadgeType == BadgeTypeIcon }

// HasBadge reports whether a badge is shown.
func (b Badge) HasBadge() bool {
	switch {
	case b.IsDot():
		return b.BadgeDotColor != ""
	case b.IsIcon():
		return b.BadgeIcon != ""
	}
	return b.BadgeText != ""
}

// BadgeColors are the Tabler palette colours a badge can use.
var BadgeColors = []string{"blue", "azure", "indigo", "purple", "pink", "red", "orange", "yellow", "lime", "green", "teal", "cyan"}

// Normalize turns the background class of an older text badge ("bg-pink",
// "bg-pink-lt") into its colour and light flag.
func (b Badge) Normalize() Badge {
	if b.BadgeBG != "" && b.BadgeDotColor == "" && !b.IsDot() && !b.IsIcon() {
		color, light := strings.CutSuffix(strings.TrimPrefix(b.BadgeBG, "bg-"), "-lt")
		if slices.Contains(BadgeColors, color) {
			b.BadgeDotColor, b.BadgeLight = color, light
		}
	}
	b.BadgeBG, b.BadgeFG = "", ""
	return b
}

// BadgeDotHex returns the colour of the badge when it is a custom #rrggbb
// colour rather than one of the BadgeColors.
func (b Badge) BadgeDotHex() string { return HexColor(b.BadgeDotColor) }

// BadgeHexFG returns the text colour that reads well on a solid text badge
// with a custom colour.
func (b Badge) BadgeHexFG() string {
	hex := b.BadgeDotHex()
	if hex == "" {
		return ""
	}
	rgb, _ := strconv.ParseUint(hex[1:], 16, 32)
	r, g, bl := float64(rgb>>16&0xff), float64(rgb>>8&0xff), float64(rgb&0xff)
	if (0.299*r+0.587*g+0.114*bl)/255 > 0.6 {
		return "#1d273b"
	}
	return "#ffffff"
}

// BadgeClass returns the CSS classes of the badge span.
func (b Badge) BadgeClass() string {
	var cls string
	hex := b.BadgeDotHex() != ""
	switch {
	case b.IsDot():
		cls = "status-dot"
		if !hex {
			cls += " status-" + b.BadgeDotColor
		}
		if b.BadgeDotAnimated {
			cls += " status-dot-animated"
		}
	case b.IsIcon():
		cls = "badge-icon ti ti-" + b.BadgeIcon
		if b.BadgeDotColor != "" && !hex {
			cls += " text-" + b.BadgeDotColor
		}
	default:
		cls = "badge"
		switch {
		case b.BadgeDotColor == "":
		case hex && b.BadgeLight:
			cls += " badge-custom-lt"
		case hex:
			cls += " badge-custom"
		case b.BadgeLight:
			cls += " bg-" + b.BadgeDotColor + "-lt"
		default:
			cls += " bg-" + b.BadgeDotColor + " text-" + b.BadgeDotColor + "-fg"
		}
	}
	if b.BadgeStyle != BadgeInline {
		cls += " badge-notification"
	}
	return cls
}
