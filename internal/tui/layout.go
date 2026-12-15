package tui

type FocusPane int

const (
	PaneSpecs FocusPane = iota
	PaneRequest
	PaneResponse
)

func (p FocusPane) Next() FocusPane {
	return (p + 1) % 3
}

func (p FocusPane) Prev() FocusPane {
	return (p + 2) % 3
}

type LayoutMode int

const (
	LayoutSideBySide LayoutMode = iota
	LayoutStacked
	LayoutTooSmall
)

const (
	SideBySideMinWidth = 100
	MinTerminalWidth   = 36
	MinTerminalHeight  = 12
)

type Rect struct {
	Width  int
	Height int
}

type Layout struct {
	Mode         LayoutMode
	Width        int
	Height       int
	HeaderHeight int
	HelpHeight   int
	StatusHeight int
	Specs        Rect
	Request      Rect
	Response     Rect
}

func ComputeLayout(width, height int, fullHelp bool) Layout {
	return computeLayout(width, height, fullHelp, false)
}

func computeLayout(width, height int, fullHelp, hasStatus bool) Layout {
	helpHeight := 1
	if fullHelp {
		helpHeight = 4
	}
	headerHeight := 1
	statusHeight := 0
	if hasStatus {
		statusHeight = 1
	}

	layout := Layout{
		Width:        width,
		Height:       height,
		HeaderHeight: headerHeight,
		HelpHeight:   helpHeight,
		StatusHeight: statusHeight,
	}

	if width < MinTerminalWidth || height < MinTerminalHeight {
		layout.Mode = LayoutTooSmall
		return layout
	}

	bodyHeight := max(height-headerHeight-helpHeight-statusHeight, 9)

	if width >= SideBySideMinWidth {
		layout.Mode = LayoutSideBySide
		specsWidth := clamp(width/4, 24, 38)
		remaining := width - specsWidth
		reqWidth := remaining / 2
		respWidth := remaining - reqWidth

		layout.Specs = Rect{Width: specsWidth, Height: bodyHeight}
		layout.Request = Rect{Width: reqWidth, Height: bodyHeight}
		layout.Response = Rect{Width: respWidth, Height: bodyHeight}
		return layout
	}

	layout.Mode = LayoutStacked
	specsHeight := max(bodyHeight/4, 3)
	remainingHeight := max(bodyHeight-specsHeight, 6)
	reqHeight := max(remainingHeight/2, 3)
	respHeight := max(remainingHeight-reqHeight, 3)

	layout.Specs = Rect{Width: width, Height: specsHeight}
	layout.Request = Rect{Width: width, Height: reqHeight}
	layout.Response = Rect{Width: width, Height: respHeight}
	return layout
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
