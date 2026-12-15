package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/charmbracelet/x/ansi"
)

func FormatOperationRequest(
	entry OperationEntry,
	activeExample string,
	req core.Request,
	resolveErr error,
	width int,
	styles Styles,
) string {
	var b strings.Builder

	method := strings.ToUpper(strings.TrimSpace(entry.Operation.Method))
	target := req.URL
	if resolveErr != nil || target == "" {
		target = entry.Operation.Path
	}

	b.WriteString(styles.MethodStyle(method).Render(method))
	b.WriteString(" ")
	b.WriteString(wrapLine(target, max(width-len(method)-1, 10)))
	b.WriteString("\n")

	writeOperationMeta(&b, entry, activeExample, width, styles)

	if resolveErr != nil {
		b.WriteString("\n")
		b.WriteString(FormatError(resolveErr, width, styles))
		return b.String()
	}

	b.WriteString("\n")
	b.WriteString(styles.SectionLabel.Render("Headers"))
	b.WriteString("\n")
	writeRequestHeaders(&b, req.Headers, width, styles)

	b.WriteString("\n")
	b.WriteString(styles.SectionLabel.Render("Body"))
	b.WriteString("\n")
	bodyText := formatAnyBody(req.Body)
	if bodyText == "" {
		b.WriteString(styles.Muted.Render("(empty)"))
	} else {
		b.WriteString(wrapBlock(bodyText, width))
	}

	return b.String()
}

func writeOperationMeta(b *strings.Builder, entry OperationEntry, activeExample string, width int, styles Styles) {
	op := entry.Operation
	if op.OperationID != "" && op.Summary != "" {
		line := fmt.Sprintf("Operation: %s — %s", op.OperationID, op.Summary)
		b.WriteString(styles.Muted.Render(wrapLine(line, width)))
		b.WriteString("\n")
	} else if op.OperationID != "" {
		b.WriteString(styles.Muted.Render(wrapLine("Operation: "+op.OperationID, width)))
		b.WriteString("\n")
	} else if op.Summary != "" {
		b.WriteString(styles.Muted.Render(wrapLine("Summary: "+op.Summary, width)))
		b.WriteString("\n")
	}

	if entry.DocLabel != "" {
		b.WriteString(styles.Muted.Render(wrapLine("Document: "+entry.DocLabel, width)))
		b.WriteString("\n")
	}

	if len(op.Examples) > 0 && activeExample != "" {
		line := formatExampleLine(op.Examples, activeExample)
		b.WriteString(styles.KeyLabel.Render("Example: "))
		b.WriteString(wrapLine(line, max(width-9, 10)))
		b.WriteString("\n")
	}
}

func formatExampleLine(examples []string, active string) string {
	idx := slices.Index(examples, active)
	if len(examples) <= 1 || idx < 0 {
		return active
	}
	return fmt.Sprintf("%s (%d/%d)  [ / ]", active, idx+1, len(examples))
}

func FormatResponse(resp core.Response, width int, styles Styles) string {
	var b strings.Builder

	statusLabel := resp.Status
	if statusLabel == "" && resp.StatusCode > 0 {
		statusLabel = fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	b.WriteString(styles.StatusStyle(resp.StatusCode).Render(statusLabel))
	b.WriteString("  ")
	b.WriteString(styles.Muted.Render(formatDuration(resp.Duration)))
	b.WriteString("\n")

	b.WriteString("\n")
	b.WriteString(styles.SectionLabel.Render("Headers"))
	b.WriteString("\n")
	writeResponseHeaders(&b, resp.Headers, width, styles)

	b.WriteString("\n")
	b.WriteString(styles.SectionLabel.Render("Body"))
	b.WriteString("\n")
	bodyText := formatResponseBody(resp)
	if bodyText == "" {
		b.WriteString(styles.Muted.Render("(empty)"))
	} else {
		b.WriteString(wrapBlock(bodyText, width))
	}

	return b.String()
}

func FormatError(err error, width int, styles Styles) string {
	if err == nil {
		return ""
	}

	var b strings.Builder
	var reqErr *core.RequestError
	if errors.As(err, &reqErr) {
		b.WriteString(styles.ErrorTitle.Render(fmt.Sprintf("[ERROR: %s]", reqErr.Kind)))
		b.WriteString("\n")
		if reqErr.Method != "" || reqErr.URL != "" {
			b.WriteString(styles.Muted.Render(wrapLine(strings.TrimSpace(reqErr.Method+" "+reqErr.URL), width)))
			b.WriteString("\n")
		}
		detail := reqErr.Error()
		if reqErr.Err != nil {
			detail = reqErr.Err.Error()
		}
		b.WriteString("\n")
		b.WriteString(styles.ErrorBody.Render(wrapBlock(detail, width)))
		return b.String()
	}

	b.WriteString(styles.ErrorTitle.Render("[ERROR]"))
	b.WriteString("\n\n")
	b.WriteString(styles.ErrorBody.Render(wrapBlock(err.Error(), width)))
	return b.String()
}

func writeRequestHeaders(b *strings.Builder, headers map[string]string, width int, styles Styles) {
	if len(headers) == 0 {
		b.WriteString(styles.Muted.Render("(none)"))
		b.WriteString("\n")
		return
	}

	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		line := styles.KeyLabel.Render(k+": ") + headers[k]
		b.WriteString(wrapLine(line, width))
		b.WriteString("\n")
	}
}

func writeResponseHeaders(b *strings.Builder, headers http.Header, width int, styles Styles) {
	if len(headers) == 0 {
		b.WriteString(styles.Muted.Render("(none)"))
		b.WriteString("\n")
		return
	}

	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		line := styles.KeyLabel.Render(k+": ") + strings.Join(headers[k], ", ")
		b.WriteString(wrapLine(line, width))
		b.WriteString("\n")
	}
}

func formatAnyBody(body any) string {
	if body == nil {
		return ""
	}
	if s, ok := body.(string); ok {
		return prettyJSONString(s)
	}
	encoded, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return fmt.Sprint(body)
	}
	return string(encoded)
}

func formatResponseBody(resp core.Response) string {
	if resp.Body != nil {
		if s, ok := resp.Body.(string); ok {
			return prettyJSONString(s)
		}
		encoded, err := json.MarshalIndent(resp.Body, "", "  ")
		if err == nil {
			return string(encoded)
		}
	}
	return prettyJSONString(resp.RawBody)
}

func prettyJSONString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(trimmed), "", "  "); err == nil {
		return out.String()
	}
	return raw
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "0 ms"
	}
	ms := float64(d) / float64(time.Millisecond)
	if ms < 10 {
		return fmt.Sprintf("%.1f ms", ms)
	}
	return fmt.Sprintf("%d ms", d.Milliseconds())
}

func wrapBlock(text string, width int) string {
	if width <= 4 {
		return text
	}
	return ansi.Hardwrap(text, width, true)
}

func wrapLine(line string, width int) string {
	if width <= 4 {
		return line
	}
	return ansi.Hardwrap(line, width, true)
}
