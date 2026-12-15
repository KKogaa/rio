package entities

import "github.com/KKogaa/rio/internal/core"

type Spec = core.Spec

func CreateSpec(request Request, filename string) (Spec, error) {
	return core.CreateSpec(request, filename)
}
