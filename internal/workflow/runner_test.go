package workflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	"github.com/KKogaa/rio/internal/workflow"
)

const (
	fakeToken  = "fake/token value+1"
	fakeAPIKey = "fake-api-key-value"
	bigID      = "9007199254740993"
)

const authDoc = `openapi: 3.0.3
info: {title: Auth, version: "1"}
servers:
  - url: "{{base}}"
paths:
  /login:
    post:
      operationId: login
      requestBody:
        content:
          application/json:
            example: {username: demo, password: "{{password}}"}
      responses:
        "200": {description: ok}
`

const usersDoc = `openapi: 3.0.3
info: {title: Users, version: "1"}
servers:
  - url: "{{base}}"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            example: {name: nobody}
      responses:
        "201": {description: ok}
  /users/{id}:
    parameters:
      - {name: id, in: path, required: true, example: "0"}
    get:
      operationId: getUser
      responses:
        "200": {description: ok}
    delete:
      operationId: deleteUser
      responses:
        "204": {description: ok}
`

type hit struct {
	method, path, auth, body, apiKey string
}

type api struct {
	*httptest.Server
	mu   sync.Mutex
	hits []hit
}

func (a *api) seen() []hit {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.hits)
}

func newAPI(t *testing.T) *api {
	t.Helper()
	a := &api{}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "fake-cookie-value", Path: "/"})
		encoded, _ := json.Marshal(fakeToken)
		reply(w, 200, `{"access_token":`+string(encoded)+`,"hint":"{{api_key}}"}`)
	})
	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		name, _ := json.Marshal(in["name"])
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		auth, _ := json.Marshal(r.Header.Get("Authorization"))
		reply(w, 201, `{"id":`+bigID+`,"name":`+string(name)+`,"echo":`+string(auth)+`}`)
	})
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"id":"`+r.PathValue("id")+`","tags":["a"]}`)
	})
	mux.HandleFunc("DELETE /users/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /users/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/users/1", http.StatusFound)
	})
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		a.mu.Lock()
		a.hits = append(a.hits, hit{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(body), r.Header.Get("X-Api-Key")})
		a.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(a.Close)
	return a
}

type fixture struct {
	store       *store.Store
	auth, users string
	authAPI     *api
	usersAPI    *api
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path, err := store.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := fixture{store: st, auth: t.TempDir(), users: t.TempDir(), authAPI: newAPI(t), usersAPI: newAPI(t)}
	f.project(t, f.auth, "auth.yaml", authDoc,
		env.Var{Key: "base", Value: f.authAPI.URL},
		env.Var{Key: "password", Value: "fake-password-value"},
		env.Var{Key: "who", Value: "auth-env"})
	f.project(t, f.users, "users.yaml", usersDoc,
		env.Var{Key: "base", Value: f.usersAPI.URL},
		env.Var{Key: "api_key", Value: fakeAPIKey},
		env.Var{Key: "who", Value: "users-env"})
	return f
}

func (f fixture) project(t *testing.T, dir, name, doc string, vars ...env.Var) {
	t.Helper()
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutEnvironment(ctx, dir, env.Environment{Name: "dev", Vars: vars}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetActiveEnvironment(ctx, dir, "dev"); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) parse(t *testing.T, source string) workflow.Workflow {
	t.Helper()
	source = strings.NewReplacer("AUTH", f.auth, "USERS", f.users).Replace(source)
	w, err := workflow.Parse([]byte(source), "test")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (f fixture) runner() workflow.Runner {
	return workflow.Runner{Store: f.store, Timeout: 5 * time.Second, MinSecretLen: 4}
}

const chain = `
name: lifecycle
steps:
  - name: login
    project: AUTH
    operation: login
    extract:
      token: $.access_token
      session: {from: "header:Set-Cookie", secret: true}
      code: status
  - name: create
    project: USERS
    operation: createUser
    headers: {Authorization: "Bearer {{token}}", X-Api-Key: "{{api_key}}"}
    body: {name: "{{who}}", session: "{{session}}"}
    extract: {user_id: $.id}
    expect:
      status: 201
      body:
        - {path: $.name, equals: "{{who}}"}
        - {path: $.id, exists: true}
        - {path: $.missing, exists: false}
  - name: read
    project: USERS
    operation: "GET /users/{id}"
    params: {id: "{{user_id}}"}
    headers: {Authorization: "Bearer {{token}}"}
    expect:
      body:
        - {path: "$.tags[0]", equals: a}
  - name: delete
    project: USERS
    operation: deleteUser
    params: {id: "{{user_id}}"}
    headers: {Authorization: "Bearer {{token}}"}
    expect: {status: [200, 204]}
`

func assertNoSecrets(t *testing.T, v any, secrets ...string) {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		for _, form := range []string{secret, url.QueryEscape(secret), url.PathEscape(secret), env.JSONEscape(secret)} {
			if strings.Contains(string(encoded), form) {
				t.Errorf("output holds the secret %q: %s", form, encoded)
			}
		}
	}
}

func statuses(result workflow.RunResult) []workflow.Status {
	var out []workflow.Status
	for _, step := range result.Steps {
		out = append(out, step.Status)
	}
	return out
}

func TestRunChainsStepsAcrossProjectsAndScrubs(t *testing.T) {
	f := newFixture(t)
	var events []workflow.StepResult
	runner := f.runner()
	runner.OnStep = func(s workflow.StepResult) { events = append(events, s) }

	result := runner.Run(context.Background(), f.parse(t, chain), workflow.RunOptions{})

	if result.Status != workflow.StatusPassed || result.Passed != 4 {
		t.Fatalf("result = %+v", result)
	}
	hits := f.usersAPI.seen()
	if len(hits) != 3 || hits[0].auth != "Bearer "+fakeToken || hits[0].apiKey != fakeAPIKey {
		t.Fatalf("hits = %+v", hits)
	}
	if !strings.Contains(hits[0].body, "users-env") || !strings.Contains(hits[0].body, "fake-cookie-value") {
		t.Errorf("create body = %s", hits[0].body)
	}
	if hits[1].path != "/users/"+bigID || hits[2].method != http.MethodDelete || hits[2].path != "/users/"+bigID {
		t.Errorf("hits = %+v", hits)
	}
	login := result.Steps[0]
	if login.Extracted["token"] != "***" || login.Extracted["session"] != "***" || login.Extracted["code"] != "200" {
		t.Errorf("extracted = %v", login.Extracted)
	}
	if !login.Sent || login.Env != "dev" || result.Steps[1].Request.Headers["Authorization"] != "Bearer ***" {
		t.Errorf("steps = %+v", result.Steps[:2])
	}
	secrets := []string{fakeToken, fakeAPIKey, "fake-password-value", "fake-cookie-value"}
	assertNoSecrets(t, result, secrets...)
	assertNoSecrets(t, events, secrets...)
	if len(events) != 8 || events[0].Status != workflow.StatusRunning || events[1].Status != workflow.StatusPassed {
		t.Errorf("events = %+v", events)
	}
}

func TestRunScrubsSecretsOfLaterSteps(t *testing.T) {
	f := newFixture(t)
	w := f.parse(t, `
name: later
steps:
  - {name: login, project: AUTH, operation: login, headers: {X-Note: fake-api-key-value}}
  - {name: create, project: USERS, operation: createUser}
`)
	assertNoSecrets(t, f.runner().Run(context.Background(), w, workflow.RunOptions{}), fakeAPIKey)
}

func TestRunMasksSecretsTooShortToScrub(t *testing.T) {
	f := newFixture(t)
	w := f.parse(t, `
name: short
steps:
  - {name: read, project: USERS, operation: getUser, params: {id: "{{pin_token}}"}}
`)
	runner := f.runner()
	runner.Transport = failingTransport{}

	result := runner.Run(context.Background(), w, workflow.RunOptions{Vars: map[string]string{"pin_token": "q7z"}})

	step := result.Steps[0]
	if step.ErrorKind != workflow.ErrorTransport || !step.Sent {
		t.Fatalf("step = %+v", step)
	}
	assertNoSecrets(t, result, "q7z")
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

func TestRunFailureStopsOrContinues(t *testing.T) {
	cases := []struct {
		name  string
		step  string
		kind  workflow.ErrorKind
		error string
		sent  bool
	}{
		{"unknown var", `params: {id: "{{nope}}"}`, workflow.ErrorUnknownVars, "nope", false},
		{"unknown expected var", `expect: {body: [{path: $.id, equals: "{{nope}}"}]}`, workflow.ErrorUnknownVars, "nope", false},
		{"unknown operation", "document: absent.yaml", workflow.ErrorLoad, "absent.yaml", false},
		{"status", "expect: {status: 418}", workflow.ErrorAssertion, "got 200", true},
		{"body", "expect: {body: [{path: $.id, equals: 0}]}", workflow.ErrorAssertion, "the value differs", true},
		{"body exists", "expect: {body: [{path: $.nope, exists: true}]}", workflow.ErrorAssertion, "missing key", true},
		{"extract", "extract: {x: $.nope}", workflow.ErrorExtract, "missing key", true},
		{"header", "extract: {x: \"header:X-Nope\"}", workflow.ErrorExtract, "X-Nope", true},
	}
	for _, tc := range cases {
		for _, carryOn := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFixture(t)
				source := `
name: failing
steps:
  - {name: first, project: USERS, operation: createUser, expect: {status: 201}}
  - name: broken
    project: USERS
    operation: getUser
    ` + tc.step + `
  - {name: third, project: USERS, operation: getUser}
  - {name: fourth, project: USERS, operation: deleteUser}
`
				w := f.parse(t, source)
				w.Steps[1].ContinueOnFailure = carryOn

				result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

				broken := result.Steps[1]
				if broken.ErrorKind != tc.kind || !strings.Contains(broken.Error, tc.error) || broken.Sent != tc.sent {
					t.Fatalf("broken = %+v", broken)
				}
				want := []workflow.Status{"passed", "failed", "skipped", "skipped"}
				sent := 1
				if carryOn {
					want, sent = []workflow.Status{"passed", "failed", "passed", "passed"}, 3
				}
				if tc.sent {
					sent++
				}
				if got := statuses(result); !slices.Equal(got, want) || result.Status != workflow.StatusFailed {
					t.Errorf("statuses = %v, want %v", got, want)
				}
				if got := len(f.usersAPI.seen()); got != sent {
					t.Errorf("server hits = %d, want %d", got, sent)
				}
			})
		}
	}
}

func TestRunRejectsExtractedPlaceholder(t *testing.T) {
	f := newFixture(t)
	w := f.parse(t, `
name: hostile
steps:
  - {name: login, project: AUTH, operation: login, extract: {hint: $.hint}}
  - {name: read, project: USERS, operation: getUser, params: {id: "{{hint}}"}}
`)

	result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

	if result.Steps[0].ErrorKind != workflow.ErrorExtract || len(f.usersAPI.seen()) != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunVariablePrecedence(t *testing.T) {
	cases := []struct {
		name     string
		vars     string
		given    map[string]string
		extract  string
		received string
	}{
		{"env", "{}", nil, "", "users-env"},
		{"workflow over env", "{who: wf}", nil, "", "wf"},
		{"var over workflow", "{who: wf}", map[string]string{"who": "given"}, "", "given"},
		{"extracted over var", "{who: wf}", map[string]string{"who": "given"}, "extract: {who: status}", "200"},
		{"workflow references env", `{who: "as-{{api_key}}"}`, nil, "", "as-" + fakeAPIKey},
		{"workflow references var", `{who: "{{other}}"}`, map[string]string{"other": "given"}, "", "given"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.parse(t, `
name: precedence
vars: `+tc.vars+`
steps:
  - {name: first, project: USERS, operation: getUser, `+tc.extract+`}
  - {name: second, project: USERS, operation: createUser, body: {name: "{{who}}"}, expect: {status: 201}}
`)

			result := f.runner().Run(context.Background(), w, workflow.RunOptions{Vars: tc.given})

			if result.Status != workflow.StatusPassed {
				t.Fatalf("result = %+v", result)
			}
			if body := f.usersAPI.seen()[1].body; body != `{"name":"`+tc.received+`"}` {
				t.Errorf("body = %s, want name %s", body, tc.received)
			}
			assertNoSecrets(t, result.Steps[1].Request, fakeAPIKey)
		})
	}
}

func TestRunUnresolvedWorkflowVarDoesNotFallBackToEnv(t *testing.T) {
	f := newFixture(t)
	w := f.parse(t, `
name: unresolved
vars: {who: "{{nope}}"}
steps:
  - {name: create, project: USERS, operation: createUser, body: {name: "{{who}}"}}
`)

	result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

	if result.Steps[0].ErrorKind != workflow.ErrorUnknownVars || len(f.usersAPI.seen()) != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunStepEnvironment(t *testing.T) {
	f := newFixture(t)
	err := f.store.PutEnvironment(context.Background(), f.users, env.Environment{Name: "prod", Vars: []env.Var{
		{Key: "base", Value: f.usersAPI.URL}, {Key: "who", Value: "users-prod"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	w := f.parse(t, `
name: envs
steps:
  - {name: prod, project: USERS, operation: createUser, env: prod, body: {name: "{{who}}"}, expect: {status: 201}}
  - {name: none, project: USERS, operation: createUser, env: none}
`)

	result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

	if result.Steps[0].Env != "prod" || !strings.Contains(f.usersAPI.seen()[0].body, "users-prod") {
		t.Errorf("prod step = %+v", result.Steps[0])
	}
	if result.Steps[1].ErrorKind != workflow.ErrorUnknownVars || result.Steps[1].Env != "" {
		t.Errorf("none step = %+v", result.Steps[1])
	}
}

func TestRunSendsGivenVarsLiterally(t *testing.T) {
	f := newFixture(t)
	w := f.parse(t, `
name: literal
steps:
  - {name: create, project: USERS, operation: createUser, body: {name: "{{who}}"}, expect: {status: 201, body: [{path: $.id, equals: 1}]}}
`)
	given := map[string]string{"who": "plain {api_key}"}

	step := f.runner().Run(context.Background(), w, workflow.RunOptions{Vars: given}).Steps[0]

	if body := f.usersAPI.seen()[0].body; body != `{"name":"plain {api_key}"}` {
		t.Errorf("body = %s", body)
	}
	if step.ErrorKind != workflow.ErrorAssertion || strings.Contains(step.Error, bigID) {
		t.Errorf("an assertion error must not quote response values: %+v", step)
	}
}

func TestRunScrubsDeclaredSecretsOfAFailedStep(t *testing.T) {
	for name, step := range map[string]string{
		"failed check":   `expect: {status: 201}, extract: {token: $.access_token}`,
		"failed extract": `extract: {token: $.access_token, zzz: $.nope}`,
		"earlier failed": `extract: {aaa: $.nope, token: $.access_token}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			w := f.parse(t, "name: leak\nsteps:\n  - {name: login, project: AUTH, operation: login, "+step+"}\n")
			var events []workflow.StepResult
			runner := f.runner()
			runner.OnStep = func(s workflow.StepResult) { events = append(events, s) }

			result := runner.Run(context.Background(), w, workflow.RunOptions{})

			if result.Status != workflow.StatusFailed {
				t.Fatalf("result = %+v", result)
			}
			assertNoSecrets(t, result, fakeToken)
			assertNoSecrets(t, events, fakeToken)
		})
	}
}

func TestRunEqualsKeepsLargeNumbersExact(t *testing.T) {
	f := newFixture(t)
	w := f.parse(t, `
name: exact
steps:
  - {name: create, project: USERS, operation: createUser, expect: {status: 201, body: [{path: $.id, equals: `+bigID+`}]}}
  - {name: other, project: USERS, operation: createUser, expect: {status: 201, body: [{path: $.id, equals: 9007199254740992}]}}
`)

	result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

	if got := statuses(result); !slices.Equal(got, []workflow.Status{"passed", "failed"}) {
		t.Fatalf("steps = %+v", result.Steps)
	}
}

func TestRunExtractsDecimalsAsReceived(t *testing.T) {
	f := newFixture(t)
	const decimal = "12345678901234567.89"
	f.usersAPI.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":`+decimal+`}`)
	})
	w := f.parse(t, `
name: decimals
steps:
  - {name: create, project: USERS, operation: createUser, extract: {total: $.id}}
`)

	result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

	if got := result.Steps[0].Extracted["total"]; got != decimal {
		t.Errorf("extracted = %q, result = %+v", got, result)
	}
}

func TestRunScrubsNumericSecretsInEveryForm(t *testing.T) {
	f := newFixture(t)
	f.usersAPI.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":12345678.50}`)
	})
	w := f.parse(t, `
name: numeric
steps:
  - {name: create, project: USERS, operation: createUser, extract: {token: $.id}}
`)

	result := f.runner().Run(context.Background(), w, workflow.RunOptions{})

	assertNoSecrets(t, result, "12345678.5")
}

func TestRunHostCheck(t *testing.T) {
	refuse := errors.New("host refused")
	cases := []struct {
		name    string
		refused string
		sent    bool
		hits    int
	}{
		{"before the request", "/users/redirect", false, 0},
		{"on a redirect", "/users/1", true, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			runner := f.runner()
			runner.HostCheck = func(prepared cli.PreparedProjectSend, rawURL string) error {
				if prepared.EnvVars["base"] != f.usersAPI.URL {
					t.Errorf("env vars = %v", prepared.EnvVars)
				}
				if strings.HasSuffix(rawURL, tc.refused) {
					return refuse
				}
				return nil
			}
			w := f.parse(t, `
name: guarded
steps:
  - {name: read, project: USERS, operation: getUser, params: {id: redirect}}
`)

			step := runner.Run(context.Background(), w, workflow.RunOptions{}).Steps[0]

			if step.ErrorKind != workflow.ErrorHost || step.Sent != tc.sent || !strings.Contains(step.Error, "host refused") {
				t.Fatalf("step = %+v", step)
			}
			if got := len(f.usersAPI.seen()); got != tc.hits {
				t.Errorf("hits = %d, want %d", got, tc.hits)
			}
		})
	}
}

func TestRunCancelSkipsTheRest(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := f.runner()
	runner.OnStep = func(s workflow.StepResult) {
		if s.Status == workflow.StatusPassed {
			cancel()
		}
	}

	result := runner.Run(ctx, f.parse(t, chain), workflow.RunOptions{})

	want := []workflow.Status{"passed", "skipped", "skipped", "skipped"}
	if got := statuses(result); !slices.Equal(got, want) || result.Status != workflow.StatusFailed {
		t.Fatalf("statuses = %v", got)
	}
	if len(f.usersAPI.seen()) != 0 {
		t.Error("a skipped step was sent")
	}
}
