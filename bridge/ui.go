package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Console styling. Windows 10+ understands ANSI colours once virtual terminal
// processing is switched on (enableVT, in console_windows.go). NO_COLOR turns it off.

var useColor = os.Getenv("NO_COLOR") == ""

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cTeal   = "\x1b[38;5;37m"
	cMint   = "\x1b[38;5;121m"
	cGreen  = "\x1b[38;5;78m"
	cAmber  = "\x1b[38;5;214m"
	cRed    = "\x1b[38;5;203m"
	cGrey   = "\x1b[38;5;245m"
	cWhite  = "\x1b[38;5;255m"
	cBgTeal = "\x1b[48;5;23m"
)

func paint(code, s string) string {
	if !useColor {
		return s
	}
	return code + s + cReset
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

// visibleLen counts runes on screen, ignoring colour codes.
func visibleLen(s string) int { return len([]rune(stripANSI(s))) }

// truncate cuts s to n visible characters (keeping colour codes intact), ending with "…".
func truncate(s string, n int) string {
	if visibleLen(s) <= n {
		return s
	}
	var b strings.Builder
	seen := 0
	for i := 0; i < len(s); {
		if loc := ansiRe.FindStringIndex(s[i:]); loc != nil && loc[0] == 0 {
			b.WriteString(s[i : i+loc[1]])
			i += loc[1]
			continue
		}
		r := []rune(s[i:])[0]
		if seen == n-1 {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		seen++
		i += len(string(r))
	}
	if useColor {
		b.WriteString(cReset)
	}
	return b.String()
}

func padRight(s string, n int) string {
	if d := n - visibleLen(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func banner() string {
	art := []string{
		` _     ___ _____ _____ ____ ___ ____  _____ `,
		`| |   |_ _|  ___|_   _/ ___|_ _|  _ \| ____|`,
		`| |    | || |_    | | \___ \| || | | |  _|  `,
		`| |___ | ||  _|   | |  ___) | || |_| | |___ `,
		`|_____|___|_|     |_| |____/___|____/|_____|`,
	}
	var b strings.Builder
	b.WriteString("\n")
	for i, l := range art {
		col := cTeal
		if i >= 3 {
			col = cMint
		}
		b.WriteString("  " + paint(cBold+col, l) + "\n")
	}
	b.WriteString("  " + paint(cGrey, "Read it, explain it, print it.  OBD-II reads and clear codes only.") + "\n\n")
	return b.String()
}

func okMark() string   { return paint(cBold+cGreen, "√") }
func warnMark() string { return paint(cBold+cAmber, "▲") }
func badMark() string  { return paint(cBold+cRed, "×") }

func label(s string) string  { return paint(cGrey, s) }
func strong(s string) string { return paint(cBold+cWhite, s) }

// bar draws a horizontal gauge: filled part coloured by zone.
func bar(v, lo, hi float64, width int, zoneColor string) string {
	if hi <= lo {
		hi = lo + 1
	}
	f := (v - lo) / (hi - lo)
	if f < 0 {
		f = 0
	}
	if f > 1 {
		f = 1
	}
	n := int(f*float64(width) + 0.5)
	return paint(zoneColor, strings.Repeat("█", n)) + paint(cDim+cGrey, strings.Repeat("░", width-n))
}

// progress draws "▰▰▰▱▱ 3/5".
func progress(n, of, width int) string {
	if n > of {
		n = of
	}
	f := width * n / of
	col := cAmber
	if n >= of {
		col = cGreen
	}
	return paint(col, strings.Repeat("█", f)) + paint(cDim+cGrey, strings.Repeat("░", width-f)) + fmt.Sprintf(" %2d/%d", n, of)
}

func box(title string, lines []string, width int) string {
	var b strings.Builder
	t := " " + title + " "
	b.WriteString(paint(cTeal, "┌─") + paint(cBold+cWhite, t) + paint(cTeal, strings.Repeat("─", max(0, width-visibleLen(t)-3))+"┐") + "\n")
	for _, l := range lines {
		b.WriteString(paint(cTeal, "│ ") + padRight(truncate(l, width-4), width-4) + paint(cTeal, " │") + "\n")
	}
	b.WriteString(paint(cTeal, "└"+strings.Repeat("─", width-2)+"┘") + "\n")
	return b.String()
}

// processBitsAll is 32 or 64: which kind of J2534 driver this build can load.
func processBitsAll() int { return strconv.IntSize }
