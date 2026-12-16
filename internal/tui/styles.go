package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type Styles struct {
	Header         lipgloss.Style
	HeaderMeta     lipgloss.Style
	Pane           lipgloss.Style
	PaneFocused    lipgloss.Style
	PaneTitle      lipgloss.Style
	PaneTitleFocus lipgloss.Style
	SelectedItem   lipgloss.Style
	NormalItem     lipgloss.Style
	Muted          lipgloss.Style
	SectionLabel   lipgloss.Style
	KeyLabel       lipgloss.Style
	ErrorTitle     lipgloss.Style
	ErrorBody      lipgloss.Style
	EmptyState     lipgloss.Style
	StatusOK       lipgloss.Style
	StatusRedirect lipgloss.Style
	StatusClient   lipgloss.Style
	StatusServer   lipgloss.Style
	MethodGet      lipgloss.Style
	MethodPost     lipgloss.Style
	MethodPut      lipgloss.Style
	MethodDelete   lipgloss.Style
	MethodOther    lipgloss.Style
	HelpBar        lipgloss.Style
	FieldIdle      lipgloss.Style
	FieldFocus     lipgloss.Style
	FieldInsert    lipgloss.Style
	FieldChanged   lipgloss.Style
	Placeholder    lipgloss.Style
	ModeNormal     lipgloss.Style
	ModeInsert     lipgloss.Style
}

func DefaultStyles() Styles {
	return Styles{
		Header: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(lipgloss.Color("62")).
			Padding(0, 1),
		HeaderMeta: lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")).
			Padding(0, 1),
		Pane: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1),
		PaneFocused: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("63")).
			Padding(0, 1),
		PaneTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("246")),
		PaneTitleFocus: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("63")),
		SelectedItem: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(lipgloss.Color("62")),
		NormalItem: lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")),
		Muted: lipgloss.NewStyle().
			Foreground(lipgloss.Color("244")),
		SectionLabel: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("81")),
		KeyLabel: lipgloss.NewStyle().
			Foreground(lipgloss.Color("117")),
		ErrorTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("203")),
		ErrorBody: lipgloss.NewStyle().
			Foreground(lipgloss.Color("210")),
		EmptyState: lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")),
		StatusOK: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("42")),
		StatusRedirect: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("214")),
		StatusClient: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("208")),
		StatusServer: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("196")),
		MethodGet: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("42")),
		MethodPost: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("214")),
		MethodPut: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("81")),
		MethodDelete: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("196")),
		MethodOther: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("177")),
		HelpBar: lipgloss.NewStyle().
			Foreground(lipgloss.Color("244")),
		FieldIdle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("240")),
		FieldFocus: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("63")),
		FieldInsert: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("42")),
		FieldChanged: lipgloss.NewStyle().
			Foreground(lipgloss.Color("214")),
		Placeholder: lipgloss.NewStyle().
			Foreground(lipgloss.Color("240")).
			Faint(true).
			Italic(true),
		ModeNormal: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(lipgloss.Color("63")),
		ModeInsert: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(lipgloss.Color("42")),
	}
}

func (s Styles) MethodStyle(method string) lipgloss.Style {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "GET":
		return s.MethodGet
	case "POST":
		return s.MethodPost
	case "PUT", "PATCH":
		return s.MethodPut
	case "DELETE":
		return s.MethodDelete
	default:
		return s.MethodOther
	}
}

func (s Styles) StatusStyle(code int) lipgloss.Style {
	switch {
	case code >= 200 && code < 300:
		return s.StatusOK
	case code >= 300 && code < 400:
		return s.StatusRedirect
	case code >= 400 && code < 500:
		return s.StatusClient
	case code >= 500:
		return s.StatusServer
	default:
		return s.Muted
	}
}
