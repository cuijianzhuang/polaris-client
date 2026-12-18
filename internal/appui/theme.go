//go:build gui

package appui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Apple HIG palette (light), mirroring the approved prototype:
// system blue #0071e3, system green #34c759, system red #ff3b30,
// labels #1d1d1f / #86868b, background #f5f5f7, white cards.
var (
	colBlue      = color.NRGBA{R: 0x00, G: 0x71, B: 0xe3, A: 0xff}
	colLink      = color.NRGBA{R: 0x00, G: 0x66, B: 0xcc, A: 0xff}
	colGreen     = color.NRGBA{R: 0x34, G: 0xc7, B: 0x59, A: 0xff}
	colRed       = color.NRGBA{R: 0xff, G: 0x3b, B: 0x30, A: 0xff}
	colAmber     = color.NRGBA{R: 0xff, G: 0x9f, B: 0x0a, A: 0xff}
	colText      = color.NRGBA{R: 0x1d, G: 0x1d, B: 0x1f, A: 0xff}
	colMuted     = color.NRGBA{R: 0x6e, G: 0x6e, B: 0x73, A: 0xff}
	colSecondary = color.NRGBA{R: 0x86, G: 0x86, B: 0x8b, A: 0xff}
	colBG        = color.NRGBA{R: 0xf5, G: 0xf5, B: 0xf7, A: 0xff}
	colWhite     = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	colHairline  = color.NRGBA{R: 0, G: 0, B: 0, A: 0x14}
	colHover     = color.NRGBA{R: 0, G: 0, B: 0, A: 0x0a}
	colSegTrack  = color.NRGBA{R: 0xe9, G: 0xe9, B: 0xed, A: 0xff}
	colBlueDim   = color.NRGBA{R: 0x00, G: 0x71, B: 0xe3, A: 0x17}
	colAmberBG   = color.NRGBA{R: 0xff, G: 0xf8, B: 0xec, A: 0xff}
	colAmberLine = color.NRGBA{R: 0xff, G: 0x9f, B: 0x0a, A: 0x66}
	colGrayDot   = color.NRGBA{R: 0xc7, G: 0xc7, B: 0xcc, A: 0xff}
)

type appleTheme struct{ fallback fyne.Theme }

func newAppleTheme() fyne.Theme { return &appleTheme{fallback: theme.DefaultTheme()} }

func (t *appleTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNameBackground, theme.ColorNameOverlayBackground, theme.ColorNameMenuBackground:
		return colBG
	case theme.ColorNameForeground:
		return colText
	case theme.ColorNamePrimary, theme.ColorNameHyperlink, theme.ColorNameSelection, theme.ColorNameFocus:
		return colBlue
	case theme.ColorNameButton:
		return colWhite
	case theme.ColorNameHover:
		return colHover
	case theme.ColorNamePlaceHolder, theme.ColorNameDisabled:
		return colSecondary
	case theme.ColorNameDisabledButton:
		return colSegTrack
	case theme.ColorNameInputBackground:
		return colWhite
	case theme.ColorNameInputBorder, theme.ColorNameSeparator, theme.ColorNameScrollBar:
		return colHairline
	case theme.ColorNameError:
		return colRed
	case theme.ColorNameSuccess:
		return colGreen
	case theme.ColorNameWarning:
		return colAmber
	case theme.ColorNameShadow:
		return color.NRGBA{A: 0x22}
	}
	return t.fallback.Color(name, theme.VariantLight)
}

func (t *appleTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return t.fallback.Icon(name)
}

func (t *appleTheme) Font(style fyne.TextStyle) fyne.Resource {
	return t.fallback.Font(style)
}

func (t *appleTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNamePadding:
		return 10
	case theme.SizeNameInnerPadding:
		return 8
	case theme.SizeNameText:
		return 13.5
	case theme.SizeNameHeadingText:
		return 20
	case theme.SizeNameSubHeadingText:
		return 15
	case theme.SizeNameInputRadius:
		return 8
	case theme.SizeNameSelectionRadius:
		return 8
	case theme.SizeNameScrollBar:
		return 6
	}
	return t.fallback.Size(name)
}
