package workflow

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// EncodeStep writes one step as the YAML that ParseStep reads.
func EncodeStep(s Step) (string, error) {
	data, err := encode(s)
	if err != nil {
		return "", fmt.Errorf("encode step %q: %w", s.Name, err)
	}
	return string(data), nil
}

// ParseStep decodes one step and rejects unknown keys. Validation happens when
// the step's workflow is saved.
func ParseStep(data []byte) (Step, error) {
	var s Step
	if err := decodeOne(data, &s); err != nil {
		return Step{}, fmt.Errorf("parse step: %w", err)
	}
	var keys map[string]yaml.Node
	if err := yaml.Unmarshal(data, &keys); err != nil {
		return Step{}, fmt.Errorf("parse step: %w", err)
	}
	_, s.HasBody = keys["body"]
	return s, nil
}
