package workflow

import (
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
)

// Status is the outcome of a run or of one of its steps.
type Status string

// The statuses of a step; a run is only passed or failed.
const (
	StatusRunning Status = "running"
	StatusPassed  Status = "passed"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)

// ErrorKind says at which stage a step failed.
type ErrorKind string

// The stages a step can fail at.
const (
	ErrorLoad        ErrorKind = "load"
	ErrorUnknownVars ErrorKind = "unknown_vars"
	ErrorHost        ErrorKind = "host"
	ErrorTransport   ErrorKind = "transport"
	ErrorAssertion   ErrorKind = "assertion"
	ErrorExtract     ErrorKind = "extract"
)

// RunResult is the outcome of a run. It holds no secret values.
type RunResult struct {
	Workflow   string       `json:"workflow"`
	Path       string       `json:"path"`
	Status     Status       `json:"status"`
	Passed     int          `json:"passed"`
	Failed     int          `json:"failed"`
	Skipped    int          `json:"skipped"`
	DurationMS int64        `json:"duration_ms"`
	Steps      []StepResult `json:"steps"`
}

// StepResult is the outcome of one step. It holds no secret values.
type StepResult struct {
	// Index is the position of the step, starting at 1.
	Index      int                  `json:"index"`
	Name       string               `json:"name"`
	Project    string               `json:"project"`
	Env        string               `json:"env,omitempty"`
	Operation  string               `json:"operation"`
	Status     Status               `json:"status"`
	Sent       bool                 `json:"sent"`
	Request    *cli.RequestSummary  `json:"request,omitempty"`
	Response   *cli.ResponseSummary `json:"response,omitempty"`
	Checks     []CheckResult        `json:"checks,omitempty"`
	Extracted  map[string]string    `json:"extracted,omitempty"`
	Error      string               `json:"error,omitempty"`
	ErrorKind  ErrorKind            `json:"error_kind,omitempty"`
	DurationMS int64                `json:"duration_ms"`
}

// CheckResult is one assertion on a response.
type CheckResult struct {
	Check   string `json:"check"`
	Passed  bool   `json:"passed"`
	Message string `json:"message,omitempty"`
}

// stepRecord is a step's outcome before scrubbing: a secret found by a later step
// must also be removed from the earlier ones.
type stepRecord struct {
	result   StepResult
	response *core.Response
}

func (r stepRecord) scrubbed(scrub *strings.Replacer) StepResult {
	out := r.result
	out.Error = scrub.Replace(out.Error)
	if out.Request != nil {
		request := cli.ScrubRequest(*out.Request, scrub)
		out.Request = &request
	}
	if out.Extracted != nil {
		extracted := make(map[string]string, len(out.Extracted))
		for name, value := range out.Extracted {
			extracted[name] = scrub.Replace(value)
		}
		out.Extracted = extracted
	}
	if r.response != nil {
		out.Response = scrubbedResponse(*r.response, scrub)
	}
	return out
}

func scrubbedResponse(resp core.Response, scrub *strings.Replacer) *cli.ResponseSummary {
	resp = env.ScrubResponse(resp, scrub)
	summary := cli.BuildSendOutput(cli.PreparedSend{}, resp).Response
	summary.Status = scrub.Replace(summary.Status)
	summary.ContentType = scrub.Replace(summary.ContentType)
	summary.Headers = cli.ScrubHeader(summary.Headers, scrub)
	return &summary
}

func tally(w Workflow, steps []StepResult) RunResult {
	count := map[Status]int{}
	for _, step := range steps {
		count[step.Status]++
	}
	out := RunResult{
		Workflow: w.Name,
		Path:     w.Path,
		Status:   StatusFailed,
		Passed:   count[StatusPassed],
		Failed:   count[StatusFailed],
		Skipped:  count[StatusSkipped],
		Steps:    steps,
	}
	if out.Passed == len(steps) {
		out.Status = StatusPassed
	}
	return out
}
