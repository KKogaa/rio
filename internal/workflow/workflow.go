// Package workflow defines multi-step request workflows stored as YAML files.
package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/KKogaa/rio/internal/env"
)

// Workflow is an ordered list of operations, possibly from several projects.
type Workflow struct {
	Name        string            `yaml:"name" json:"name"`
	Description string            `yaml:"description,omitempty" json:"description,omitempty"`
	Vars        map[string]string `yaml:"vars,omitempty" json:"vars,omitempty"`
	Steps       []Step            `yaml:"steps" json:"steps"`
	// Path is the absolute path of the file the workflow was loaded from.
	Path string `yaml:"-" json:"path"`
}

// Step is one operation call of a workflow.
type Step struct {
	Name      string `yaml:"name" json:"name"`
	Project   string `yaml:"project" json:"project"`
	Document  string `yaml:"document,omitempty" json:"document,omitempty"`
	Operation string `yaml:"operation" json:"operation"`
	Case      string `yaml:"case,omitempty" json:"case,omitempty"`
	Env       string `yaml:"env,omitempty" json:"env,omitempty"`
	// SavedEdits says whether saved request edits apply; nil means true.
	SavedEdits *bool             `yaml:"saved_edits,omitempty" json:"saved_edits,omitempty"`
	Params     map[string]string `yaml:"params,omitempty" json:"params,omitempty"`
	Headers    map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Body       any               `yaml:"body,omitempty" json:"body,omitempty"`
	// HasBody is set when the body key is present, even with a null value.
	HasBody           bool               `yaml:"-" json:"-"`
	Extract           map[string]Extract `yaml:"extract,omitempty" json:"extract,omitempty"`
	Expect            Expect             `yaml:"expect,omitempty" json:"expect,omitempty"`
	ContinueOnFailure bool               `yaml:"continue_on_failure,omitempty" json:"continue_on_failure,omitempty"`
}

// MarshalYAML keeps an explicit null body, which omitempty would drop.
func (s Step) MarshalYAML() (any, error) {
	type plain Step
	var node yaml.Node
	if err := node.Encode(plain(s)); err != nil {
		return nil, err
	}
	if s.HasBody && s.Body == nil {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "body"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"})
	}
	return &node, nil
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Parse decodes and validates one workflow. When source names a YAML file, its
// stem must equal the workflow name.
func Parse(data []byte, source string) (Workflow, error) {
	w, err := decode(data)
	if err != nil {
		return Workflow{}, fmt.Errorf("parse workflow %s: %w", source, err)
	}
	if err := errors.Join(w.Validate(), checkStem(w.Name, source)); err != nil {
		return Workflow{}, fmt.Errorf("invalid workflow %s: %w", source, err)
	}
	return w, nil
}

// decodeOne strictly decodes a text that holds exactly one YAML document.
func decodeOne(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("empty file")
		}
		return err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("only one YAML document is allowed")
	}
	return nil
}

func decode(data []byte) (Workflow, error) {
	var w Workflow
	if err := decodeOne(data, &w); err != nil {
		return Workflow{}, err
	}
	var keys struct {
		Steps []map[string]yaml.Node `yaml:"steps"`
	}
	if err := yaml.Unmarshal(data, &keys); err != nil {
		return Workflow{}, err
	}
	// yaml.v3 drops null items from a struct slice but keeps them here.
	if len(keys.Steps) != len(w.Steps) {
		return Workflow{}, errors.New("steps has an empty item")
	}
	for i, step := range keys.Steps {
		_, w.Steps[i].HasBody = step["body"]
	}
	return w, nil
}

func checkStem(name, source string) error {
	ext := filepath.Ext(source)
	if !isYAMLExt(ext) {
		return nil
	}
	if stem := strings.TrimSuffix(filepath.Base(source), ext); stem != name {
		return fmt.Errorf("name %q must equal the file name %q", name, stem)
	}
	return nil
}

func isYAMLExt(ext string) bool {
	return ext == ".yaml" || ext == ".yml"
}

func checkName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid workflow name %q: use lowercase letters, digits, - and _", name)
	}
	return nil
}

// Validate reports every problem of the workflow at once.
func (w Workflow) Validate() error {
	problems := []error{checkName(w.Name)}
	for _, key := range slices.Sorted(maps.Keys(w.Vars)) {
		problems = append(problems, checkVar(key, w.Vars[key]))
	}
	if len(w.Steps) == 0 {
		problems = append(problems, errors.New("a workflow needs at least one step"))
	}
	seen := map[string]bool{}
	for i, step := range w.Steps {
		problems = append(problems, step.labeledProblems(i, seen[step.Name])...)
		seen[step.Name] = true
	}
	return errors.Join(problems...)
}

func (s Step) labeledProblems(index int, duplicate bool) []error {
	problems := s.problems()
	if duplicate {
		problems = append(problems, errors.New("duplicate step name"))
	}
	for i, err := range problems {
		problems[i] = fmt.Errorf("step %d (%q): %w", index+1, s.Name, err)
	}
	return problems
}

var wholePlaceholder = regexp.MustCompile(`^\{\{[^{}]*\}\}$`)

func checkVar(key, value string) error {
	isReference := env.HasPlaceholder(value) && wholePlaceholder.MatchString(value)
	if !env.LooksSecret(key) || value == "" || isReference {
		return nil
	}
	return fmt.Errorf("vars.%s looks like a secret: put secrets in a project environment", key)
}

func (s Step) problems() []error {
	var problems []error
	required := []struct{ field, value string }{{"name", s.Name}, {"project", s.Project}, {"operation", s.Operation}}
	for _, r := range required {
		if strings.TrimSpace(r.value) == "" {
			problems = append(problems, fmt.Errorf("%s is required", r.field))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s.Extract)) {
		if err := checkSource(s.Extract[key].From); err != nil {
			problems = append(problems, fmt.Errorf("extract %s: %w", key, err))
		}
	}
	problems = append(problems, s.Expect.problems()...)
	if err := checkValue(s.Body); err != nil {
		problems = append(problems, fmt.Errorf("body: %w", err))
	}
	return problems
}

const headerPrefix = "header:"

func checkSource(from string) error {
	if from == "status" {
		return nil
	}
	if name, ok := strings.CutPrefix(from, headerPrefix); ok {
		if strings.TrimSpace(name) == "" {
			return errors.New("header: needs a header name")
		}
		return nil
	}
	if !strings.HasPrefix(from, "$") {
		return errors.New("source must be a $ path, header:<Name> or status")
	}
	_, err := parsePath(from)
	return err
}

// checkValue rejects values that cannot be sent or compared as the JSON the author wrote.
func checkValue(v any) error {
	if hasTimestamp(v) {
		return errors.New("quote dates and times so they stay text")
	}
	if _, err := env.EncodeJSON(v); err != nil {
		return fmt.Errorf("not representable as JSON: %w", err)
	}
	return nil
}

func hasTimestamp(v any) bool {
	switch t := v.(type) {
	case time.Time:
		return true
	case map[string]any:
		return slices.ContainsFunc(slices.Collect(maps.Values(t)), hasTimestamp)
	case []any:
		return slices.ContainsFunc(t, hasTimestamp)
	default:
		return false
	}
}

// ProjectDir is the absolute specs directory of a step. It expands a leading ~
// and resolves relative paths against the workflow file.
func (w Workflow) ProjectDir(step Step) (string, error) {
	if step.Project == "" {
		return "", fmt.Errorf("step %q has no project", step.Name)
	}
	dir, err := expandHome(step.Project)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		if w.Path == "" {
			return "", fmt.Errorf("relative project %q needs a workflow file to resolve against", step.Project)
		}
		dir = filepath.Join(filepath.Dir(w.Path), dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve project %q: %w", step.Project, err)
	}
	return abs, nil
}

func expandHome(path string) (string, error) {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && !strings.HasPrefix(rest, string(os.PathSeparator))) {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expand %q: %w", path, err)
	}
	return filepath.Join(home, rest), nil
}

// Extract copies one value of a response into a workflow variable.
type Extract struct {
	// From is a $ body path, header:<Name> or status.
	From   string `yaml:"from" json:"from"`
	Secret bool   `yaml:"secret,omitempty" json:"secret,omitempty"`
}

// UnmarshalYAML accepts the source as a scalar, or a mapping with from and secret.
func (e *Extract) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		return node.Decode(&e.From)
	}
	if err := checkKeys(node, "from", "secret"); err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	type plain Extract
	return node.Decode((*plain)(e))
}

// MarshalYAML writes the short form unless the value is marked secret.
func (e Extract) MarshalYAML() (any, error) {
	if !e.Secret {
		return e.From, nil
	}
	type plain Extract
	return plain(e), nil
}

// checkKeys rejects unknown keys, which Node.Decode ignores even with KnownFields.
func checkKeys(node *yaml.Node, allowed ...string) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a mapping", node.Line)
	}
	for i := 0; i < len(node.Content); i += 2 {
		if key := node.Content[i]; !slices.Contains(allowed, key.Value) {
			return fmt.Errorf("line %d: unknown field %q", key.Line, key.Value)
		}
	}
	return nil
}

// Expect asserts on the response of a step.
type Expect struct {
	Status StatusExpect `yaml:"status,omitempty" json:"status,omitempty"`
	Body   []BodyCheck  `yaml:"body,omitempty" json:"body,omitempty"`
}

func (e Expect) problems() []error {
	var problems []error
	for _, code := range e.Status.Codes {
		if code < 100 || code > 599 {
			problems = append(problems, fmt.Errorf("expect status %d is not between 100 and 599", code))
		}
	}
	for i, check := range e.Body {
		if err := check.validate(); err != nil {
			problems = append(problems, fmt.Errorf("expect body %d: %w", i+1, err))
		}
	}
	return problems
}

// StatusExpect is a list of codes or a class such as 2 for "2xx". The zero value means 2xx.
type StatusExpect struct {
	Codes []int `json:"codes,omitempty"`
	Class int   `json:"class,omitempty"`
}

// UnmarshalYAML accepts a code, a list of codes or a class such as "2xx".
func (s *StatusExpect) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.SequenceNode {
		if len(node.Content) == 0 {
			return fmt.Errorf("line %d: empty status list", node.Line)
		}
		return node.Decode(&s.Codes)
	}
	if class, ok := strings.CutSuffix(node.Value, "xx"); ok {
		n, err := strconv.Atoi(class)
		if err != nil || n < 1 || n > 5 {
			return fmt.Errorf("line %d: status class must be 1xx to 5xx", node.Line)
		}
		s.Class = n
		return nil
	}
	var code int
	if err := node.Decode(&code); err != nil {
		return fmt.Errorf("line %d: status must be a code, a list of codes or a class like 2xx: %w", node.Line, err)
	}
	s.Codes = []int{code}
	return nil
}

// MarshalYAML writes the form UnmarshalYAML reads.
func (s StatusExpect) MarshalYAML() (any, error) {
	if s.Class != 0 {
		return fmt.Sprintf("%dxx", s.Class), nil
	}
	if len(s.Codes) == 1 {
		return s.Codes[0], nil
	}
	return s.Codes, nil
}

// BodyCheck asserts that a body path equals a value, or that it exists or not.
type BodyCheck struct {
	Path      string `json:"path"`
	Equals    any    `json:"equals,omitempty"`
	HasEquals bool   `json:"-"`
	Exists    *bool  `json:"exists,omitempty"`
}

// UnmarshalYAML records whether equals is present, so that it can be null.
func (c *BodyCheck) UnmarshalYAML(node *yaml.Node) error {
	if err := checkKeys(node, "path", "equals", "exists"); err != nil {
		return fmt.Errorf("expect body: %w", err)
	}
	var fields struct {
		Path   string `yaml:"path"`
		Equals any    `yaml:"equals"`
		Exists *bool  `yaml:"exists"`
	}
	if err := node.Decode(&fields); err != nil {
		return err
	}
	var keys map[string]yaml.Node
	if err := node.Decode(&keys); err != nil {
		return err
	}
	_, hasEquals := keys["equals"]
	*c = BodyCheck{Path: fields.Path, Equals: fields.Equals, HasEquals: hasEquals, Exists: fields.Exists}
	return nil
}

// MarshalYAML writes the form UnmarshalYAML reads.
func (c BodyCheck) MarshalYAML() (any, error) {
	out := map[string]any{"path": c.Path}
	if c.HasEquals {
		out["equals"] = c.Equals
	}
	if c.Exists != nil {
		out["exists"] = *c.Exists
	}
	return out, nil
}

func (c BodyCheck) validate() error {
	if c.HasEquals == (c.Exists != nil) {
		return errors.New("needs exactly one of equals or exists")
	}
	if _, err := parsePath(c.Path); err != nil {
		return err
	}
	return checkValue(c.Equals)
}
