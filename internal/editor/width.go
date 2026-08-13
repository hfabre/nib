package editor

import "github.com/mattn/go-runewidth"

// Three different units meet in this file and mixing them up is the classic
// source of cursor drift:
//
//	rune index  - position within a line's []rune, what buffer.Pos.Col holds
//	display col - how many terminal cells precede it, what the screen uses
//
// tabw is the file's detected tab width; a tab's width depends on where it
// starts, so every conversion needs it.
func runeWidth(r rune, atCol, tabw int) int {
	if r == '\t' {
		return tabw - atCol%tabw
	}
	if w := runewidth.RuneWidth(r); w > 0 {
		return w
	}
	return 0
}

// colOf converts a rune index into a display column.
func colOf(line []rune, idx, tabw int) int {
	col := 0
	for i := 0; i < idx && i < len(line); i++ {
		col += runeWidth(line[i], col, tabw)
	}
	return col
}

// idxAtCol converts a display column back into a rune index, rounding to the
// start of whichever rune covers that column.
func idxAtCol(line []rune, want, tabw int) int {
	col := 0
	for i, r := range line {
		w := runeWidth(r, col, tabw)
		if col+w > want {
			return i
		}
		col += w
	}
	return len(line)
}
