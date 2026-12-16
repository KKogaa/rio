package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const cursorFormat = "#{cursor_x} #{cursor_y} #{history_size} #{cursor_flag}"

// paneCursor is a position in captured content; visible is false when tmux hides it.
type paneCursor struct {
	col, line int
	visible   bool
}

// readCursor locates the cursor in a capture that starts up to history lines above
// the screen. The cursor is decoration, so any failure just hides it.
func readCursor(ctx context.Context, deps HandoffDeps, window string, history int) paneCursor {
	out, err := deps.RunTmux(ctx, []string{"display-message", "-p", "-t", window, cursorFormat})
	if err != nil {
		return paneCursor{}
	}
	var x, y, size, flag int
	if _, err := fmt.Sscan(out, &x, &y, &size, &flag); err != nil {
		return paneCursor{}
	}
	return paneCursor{col: x, line: min(size, history) + y, visible: flag == 1}
}

// drawCursor shows the cursor cell in reverse video.
func drawCursor(line string, col int) string {
	width := ansi.StringWidth(line)
	if col >= width {
		return line + strings.Repeat(" ", col-width) + "\x1b[7m \x1b[27m"
	}
	cell := ansi.Strip(ansi.Cut(line, col, col+1))
	if cell == "" {
		cell = " "
	}
	return ansi.Cut(line, 0, col) + "\x1b[7m" + cell + "\x1b[27m" + ansi.Cut(line, col+1, width)
}
