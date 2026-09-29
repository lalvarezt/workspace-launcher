package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

func applyLayoutWidths(cfg *config) {
	targetNameWidth := max(cfg.nameWidth, nameMinWidth)

	langColumnWidth := 0
	if cfg.showLanguage {
		langColumnWidth = cfg.langColumnWidth
		if langColumnWidth == 0 {
			langColumnWidth = langWidth
		}
	}

	gitColumnWidth := 0
	if cfg.showGit {
		gitColumnWidth = cfg.gitColumnWidth
		if gitColumnWidth == 0 {
			gitColumnWidth = gitMinWidth
		}
	}

	rootLabelWidth := 0
	if cfg.showRoot {
		rootLabelWidth = cfg.rootLabelWidth
	}

	ageColumnWidth := cfg.ageColumnWidth
	if ageColumnWidth == 0 {
		ageColumnWidth = ageWidth
	}
	ageTwoColumnWidth, ageOneColumnWidth := compactAgeColumnWidths(ageColumnWidth)

	reservedWidth := chromeWidth + ageColumnWidth
	if cfg.showLanguage {
		reservedWidth += langColumnWidth + gapWidth
	}
	if cfg.showGit {
		reservedWidth += gitColumnWidth + gapWidth
	}
	if cfg.showRoot {
		reservedWidth += rootLabelWidth + gapWidth
	}

	nameWidth := cfg.cols - reservedWidth
	deficit := targetNameWidth - nameWidth
	if deficit > 0 && cfg.showLanguage {
		shrink := deficit
		if maxShrink := langColumnWidth - langMinWidth; maxShrink < shrink {
			shrink = maxShrink
		}
		langColumnWidth -= shrink
		deficit -= shrink
	}
	if deficit > 0 {
		ageColumnWidth = shrinkAgeColumnWidth(ageColumnWidth, ageTwoColumnWidth, ageOneColumnWidth, deficit)
	}
	if deficit > 0 {
		reservedWidth = chromeWidth + ageColumnWidth
		if cfg.showLanguage {
			reservedWidth += langColumnWidth + gapWidth
		}
		if cfg.showGit {
			reservedWidth += gitColumnWidth + gapWidth
		}
		if cfg.showRoot {
			reservedWidth += rootLabelWidth + gapWidth
		}
		nameWidth = cfg.cols - reservedWidth
		deficit = targetNameWidth - nameWidth
	}
	if deficit > 0 && cfg.showGit {
		shrink := deficit
		if maxShrink := gitColumnWidth - gitMinWidth; maxShrink < shrink {
			shrink = maxShrink
		}
		gitColumnWidth -= shrink
		deficit -= shrink
	}
	if deficit > 0 && cfg.showRoot {
		shrink := deficit
		if maxShrink := rootLabelWidth - rootFloorWidth; maxShrink < shrink {
			shrink = maxShrink
		}
		rootLabelWidth -= shrink
	}

	reservedWidth = chromeWidth + ageColumnWidth
	if cfg.showLanguage {
		reservedWidth += langColumnWidth + gapWidth
	}
	if cfg.showGit {
		reservedWidth += gitColumnWidth + gapWidth
	}
	if cfg.showRoot {
		reservedWidth += rootLabelWidth + gapWidth
	}

	cfg.ageColumnWidth = ageColumnWidth
	cfg.langColumnWidth = langColumnWidth
	cfg.gitColumnWidth = gitColumnWidth
	cfg.rootLabelWidth = rootLabelWidth
	cfg.nameWidth = max(cfg.cols-reservedWidth, nameMinWidth)
}

func formatAge(now, epoch int64) string {
	diff := max(now-epoch, int64(0))
	days := diff / 86400
	hours := (diff % 86400) / 3600
	mins := (diff % 3600) / 60

	var storage [32]byte
	buf := storage[:0]
	buf = appendPaddedTwoDigits(buf, days)
	buf = append(buf, 'd', ' ')
	buf = appendPaddedTwoDigits(buf, hours)
	buf = append(buf, 'h', ' ')
	buf = appendPaddedTwoDigits(buf, mins)
	buf = append(buf, 'm')
	return string(buf)
}

func appendPaddedTwoDigits(buf []byte, value int64) []byte {
	if value < 10 {
		buf = append(buf, '0')
	}
	return strconv.AppendInt(buf, value, 10)
}

func computeAgeColumnWidth(now int64, details []repoDetails) int {
	width := ageWidth
	for _, detail := range details {
		age := detail.ageText
		if age == "" {
			age = formatAge(now, detail.epoch)
		}
		currentWidth := displayWidth(age) + 1
		if currentWidth > width {
			width = currentWidth
		}
	}
	return width
}

func compactAgeColumnWidths(fullWidth int) (int, int) {
	fullWidth = max(fullWidth, ageWidth)
	twoBlockWidth := max(fullWidth-4, ageTwoWidth)
	oneBlockWidth := max(fullWidth-8, ageOneWidth)

	return twoBlockWidth, oneBlockWidth
}

func shrinkAgeColumnWidth(width, twoBlockWidth, oneBlockWidth, deficit int) int {
	for deficit > 0 {
		var next int
		switch {
		case width > twoBlockWidth:
			next = twoBlockWidth
		case width > oneBlockWidth:
			next = oneBlockWidth
		default:
			return width
		}
		deficit -= width - next
		width = next
	}
	return width
}

func isCurrentRepo(cwd, dir string) bool {
	if cwd == dir {
		return true
	}
	return len(cwd) > len(dir) &&
		strings.HasPrefix(cwd, dir) &&
		cwd[len(dir)] == filepath.Separator
}

func fitField(text string, width int) string {
	if width <= 0 {
		return ""
	}
	visibleWidth := displayWidth(text)
	if visibleWidth <= width {
		padding := width - visibleWidth
		if padding == 0 {
			return text
		}
		var b strings.Builder
		b.Grow(len(text) + padding)
		b.WriteString(text)
		for range padding {
			b.WriteByte(' ')
		}
		return b.String()
	}
	if width <= 3 {
		return trimDisplayWidth(text, width)
	}
	trimmed := trimDisplayWidth(text, width-3) + "..."
	return trimmed + strings.Repeat(" ", width-displayWidth(trimmed))
}

func fitFieldRight(text string, width int) string {
	if width <= 0 {
		return ""
	}
	visibleWidth := displayWidth(text)
	if visibleWidth <= width {
		return strings.Repeat(" ", width-visibleWidth) + text
	}
	return fitField(text, width)
}

func centerField(text string, width int) string {
	if width <= 0 {
		return ""
	}

	fitted := fitField(text, width)
	trimmed := strings.TrimRight(fitted, " ")
	visibleWidth := displayWidth(trimmed)
	if visibleWidth >= width {
		return fitted
	}

	leftPad := (width - visibleWidth) / 2
	rightPad := width - visibleWidth - leftPad
	return strings.Repeat(" ", leftPad) + trimmed + strings.Repeat(" ", rightPad)
}

func displayWidth(text string) int {
	width := 0
	for len(text) > 0 && text[0] < 0x80 {
		if text[0] >= 0x20 && text[0] < 0x7f {
			width++
		}
		text = text[1:]
	}
	for _, r := range text {
		width += runeDisplayWidth(r)
	}
	return width
}

func trimDisplayWidth(text string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	width := 0
	var b strings.Builder
	for _, r := range text {
		rw := runeDisplayWidth(r)
		if width+rw > maxWidth {
			break
		}
		b.WriteRune(r)
		width += rw
	}
	return b.String()
}

func runeDisplayWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 0x20 || (r >= 0x7f && r < 0xa0):
		return 0
	case r <= unicode.MaxASCII:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case unicode.In(r, unicode.Co):
		return 1
	default:
		kind := width.LookupRune(r).Kind()
		if kind == width.EastAsianWide || kind == width.EastAsianFullwidth {
			return 2
		}
		return 1
	}
}

func paintFieldStyled(styled bool, color, text string) string {
	if !styled {
		return text
	}
	return color + text + cReset
}

// Write fitted fields into the row buffer without allocating padded strings.
func writeFieldStyled(b *strings.Builder, styled bool, color, text string, fieldWidth int, right bool) {
	if styled {
		b.WriteString(color)
	}
	if fieldWidth > 0 {
		textWidth := displayWidth(text)
		if textWidth > fieldWidth {
			b.WriteString(fitField(text, fieldWidth))
		} else {
			if !right {
				b.WriteString(text)
			}
			writePadding(b, fieldWidth-textWidth)
			if right {
				b.WriteString(text)
			}
		}
	}
	if styled {
		b.WriteString(cReset)
	}
}

func writePadding(b *strings.Builder, count int) {
	const spaces = "                                                                "
	for count > len(spaces) {
		b.WriteString(spaces)
		count -= len(spaces)
	}
	b.WriteString(spaces[:count])
}

func renderFooterRootBadge(cfg config, root string) string {
	label := pickerRootLabel(cfg, root)
	width := computeFooterRootWidth(cfg.rootLabels)
	if width == 0 {
		width = footerRootMaxWidth
	}
	text := " " + centerField(label, width) + " "
	if effectiveFzfStyle(cfg.fzfStyle) == fzfStylePlain {
		return text
	}
	return cRootText + cRootBadge + text + cReset
}

func computeFooterRootWidth(labels map[string]string) int {
	longest := displayWidth(activeRootAllLabel)
	for _, label := range labels {
		width := displayWidth(label)
		if width > longest {
			longest = width
		}
	}
	if longest > footerRootMaxWidth {
		return footerRootMaxWidth
	}
	return longest
}

func renderAgeFieldStyled(age string, width int, styled bool) string {
	var b strings.Builder
	writeAgeFieldStyled(&b, age, width, styled)
	return b.String()
}

func writeAgeFieldStyled(b *strings.Builder, age string, width int, styled bool) {
	if width <= 0 {
		return
	}

	render := func(text string, trailingPad bool) {
		if styled {
			b.WriteString(cTime)
		}
		fieldWidth := width
		if trailingPad && width > 1 {
			fieldWidth--
		}
		writeFieldStyled(b, false, "", text, fieldWidth, true)
		if trailingPad && width > 1 {
			b.WriteByte(' ')
		}
		if styled {
			b.WriteString(cReset)
		}
	}

	firstBlock, twoBlocks, ok := ageBlocks(age)
	for _, candidate := range [...]string{age, twoBlocks, firstBlock} {
		if candidate == "" {
			continue
		}
		if displayWidth(candidate)+1 <= width {
			render(candidate, true)
			return
		}
		if displayWidth(candidate) <= width {
			render(candidate, false)
			return
		}
	}
	if !ok {
		render(age, false)
		return
	}
	render(firstBlock, false)
}

func renderLangFieldStyled(lang string, width int, styled bool) string {
	text := "•  Misc"
	color := cMisc

	switch lang {
	case "Go":
		text, color = "  Go", cGo
	case "Rust":
		text, color = "  Rust", cRust
	case "Python":
		text, color = "  Python", cPython
	case "Node":
		text, color = "  Node", cNode
	case "Lua":
		text, color = "  Lua", cLua
	case "Ruby":
		text, color = "  Ruby", cRuby
	case "Nix":
		text, color = "  Nix", cNix
	}
	if width <= 0 {
		return ""
	}
	return paintFieldStyled(styled, color, fitField(text, width))
}

func gitFieldText(meta gitMeta, branch string) string {
	if !meta.present {
		return "-"
	}

	icon := gitFieldIcon(meta)
	if branch == "" || branch == "-" {
		return icon
	}
	return icon + "  " + branch
}

func gitFieldIcon(meta gitMeta) string {
	icon := ""
	switch {
	case meta.isLocked:
		icon = ""
	case meta.isWorktree:
		icon = "󰙅"
	case meta.isSubmodule:
		icon = ""
	}
	return icon
}

func gitFieldDisplayWidth(meta gitMeta, branch string) int {
	if !meta.present {
		return 1
	}
	fieldWidth := displayWidth(gitFieldIcon(meta))
	if branch != "" && branch != "-" {
		fieldWidth += 2 + displayWidth(branch)
	}
	return fieldWidth
}

func renderGitFieldStyled(meta gitMeta, branch string, width int, styled bool) string {
	if !meta.present {
		return paintFieldStyled(styled, cDim, fitField("-", width))
	}

	color := cGit
	switch {
	case meta.isLocked:
		color = cGitLock
	case meta.isWorktree:
		color = cWorktree
	case meta.isSubmodule:
		color = cSubmodule
	}
	switch meta.dirtyStatus {
	case dirtyStatusPending:
		color = cDim
	case dirtyStatusDirty:
		color = cGitDirty
	case dirtyStatusUnavailable:
		color = cGitUnavailable
	case dirtyStatusClean:
		// Keep the repository/worktree color selected above.
	default:
		if meta.dirty {
			color = cGitDirty
		}
	}

	return paintFieldStyled(styled, color, fitField(gitFieldText(meta, branch), width))
}

func ageBlocks(age string) (string, string, bool) {
	firstSpace := strings.IndexByte(age, ' ')
	if firstSpace < 0 {
		return "", "", false
	}
	firstBlock := age[:firstSpace]

	secondSpaceRel := strings.IndexByte(age[firstSpace+1:], ' ')
	if secondSpaceRel < 0 {
		return firstBlock, "", true
	}
	secondSpace := firstSpace + 1 + secondSpaceRel
	return firstBlock, age[:secondSpace], true
}
