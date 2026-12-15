package tui

import (
	"fmt"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type DetailPane struct {
	title    string
	viewport viewport.Model
	width    int
	height   int
	content  string
}

func NewDetailPane(title string) DetailPane {
	vp := viewport.New(1, 1)
	return DetailPane{
		title:    title,
		viewport: vp,
	}
}

func (p *DetailPane) SetSize(width, height int) {
	p.width = width
	p.height = height
	p.viewport.Width = max(width-4, 1)
	p.viewport.Height = max(height-3, 1)
	p.viewport.SetContent(p.content)
}

func (p DetailPane) InnerWidth() int {
	return max(p.width-4, 1)
}

func (p *DetailPane) SetContent(content string) {
	p.content = content
	p.viewport.SetContent(content)
}

func (p *DetailPane) ScrollTop() {
	p.viewport.GotoTop()
}

func (p DetailPane) YOffset() int {
	return p.viewport.YOffset
}

func (p DetailPane) Update(msg tea.Msg) (DetailPane, tea.Cmd) {
	var cmd tea.Cmd
	p.viewport, cmd = p.viewport.Update(msg)
	return p, cmd
}

func (p DetailPane) View(focused bool, badge string, styles Styles) string {
	innerWidth := max(p.width-4, 1)

	title := p.title
	titleStyle := styles.PaneTitle
	borderStyle := styles.Pane
	if focused {
		title = "▸ " + title
		titleStyle = styles.PaneTitleFocus
		borderStyle = styles.PaneFocused
	}

	if badge != "" {
		title += " " + styles.Muted.Render(badge)
	}
	if p.viewport.TotalLineCount() > p.viewport.Height {
		pct := int(p.viewport.ScrollPercent() * 100)
		title += " " + styles.Muted.Render(fmt.Sprintf("%d%%", pct))
	}

	header := ansi.Truncate(titleStyle.Render(title), innerWidth, "…")
	body := header + "\n" + p.viewport.View()

	return borderStyle.
		Width(max(p.width-2, 1)).
		Height(max(p.height-2, 1)).
		Render(body)
}
