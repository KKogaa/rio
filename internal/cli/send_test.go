package cli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/KKogaa/rio/internal/cli"
)

const prepareDoc = `openapi: 3.0.3
info:
  title: T
  version: "1"
paths:
  /users/{id}:
    get:
      operationId: getUser
      parameters:
        - name: id
          in: path
          required: true
      responses:
        "200":
          description: ok
`

func TestPrepareSendClassifiesErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.yaml"), []byte(prepareDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	noServer := cli.SendInput{Dir: dir, Document: "api.yaml", Selector: "getUser"}
	tests := []struct {
		name string
		in   cli.SendInput
		kind string
	}{
		{"operation not found", cli.SendInput{Dir: dir, Document: "api.yaml", Selector: "nope"}, cli.ErrKindOperationNotFound},
		{"missing server", noServer, cli.ErrKindMissingServerURL},
		{"spec not found", cli.SendInput{Dir: dir, Document: "gone.yaml", Selector: "getUser"}, cli.ErrKindSpecNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := cli.PrepareSend(context.Background(), false, tt.in)
			var cmdErr *cli.CommandError
			if !errors.As(err, &cmdErr) {
				t.Fatalf("err = %v, want *CommandError", err)
			}
			if cmdErr.Detail.Kind != tt.kind {
				t.Fatalf("kind = %q, want %q", cmdErr.Detail.Kind, tt.kind)
			}
		})
	}
}
