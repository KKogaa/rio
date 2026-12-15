package env_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
)

const fakeValue = "fake value/\"one\""

func mask(string) string { return "***" }

func TestSecretReplacerForms(t *testing.T) {
	quoted, err := json.Marshal(fakeValue)
	if err != nil {
		t.Fatal(err)
	}
	scrub := env.SecretReplacer([]env.Var{{Key: "api_key", Value: fakeValue}}, 1, mask)
	for _, form := range []string{
		fakeValue,
		strings.Trim(string(quoted), `"`),
		url.QueryEscape(fakeValue),
		url.PathEscape(fakeValue),
		strings.ReplaceAll(fakeValue, " ", "%20"),
	} {
		if got := scrub.Replace("<" + form + ">"); got != "<***>" {
			t.Errorf("Replace(%q) = %q", form, got)
		}
	}
}

func TestSecretReplacerKeepsShortAndPlainValues(t *testing.T) {
	scrub := env.SecretReplacer([]env.Var{{Key: "token", Value: "abc"}, {Key: "host", Value: "plain-host"}}, 4, mask)
	if got := scrub.Replace("abc plain-host"); got != "abc plain-host" {
		t.Errorf("Replace() = %q", got)
	}
}

func TestScrubError(t *testing.T) {
	scrub := env.SecretReplacer([]env.Var{{Key: "token", Value: "fake-token-value"}}, 1, mask)

	reqErr := &core.RequestError{URL: "http://x.invalid/fake-token-value", Err: errors.New("dial fake-token-value")}
	err := env.ScrubError(reqErr, scrub)
	var got *core.RequestError
	if !errors.As(err, &got) || strings.Contains(err.Error()+got.URL, "fake-token-value") {
		t.Errorf("request error = %v", err)
	}
	if err := env.ScrubError(errors.New("bad fake-token-value"), scrub); err.Error() != "bad ***" {
		t.Errorf("plain error = %v", err)
	}
	if err := env.ScrubError(context.Canceled, scrub); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled = %v", err)
	}
	if env.ScrubError(nil, scrub) != nil {
		t.Error("nil error changed")
	}
}
