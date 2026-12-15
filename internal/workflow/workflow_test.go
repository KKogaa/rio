package workflow_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/workflow"
)

const lifecycle = `
name: user-lifecycle
description: log in and create a user
vars:
  username: demo
  api_token: "{{token_from_env}}"
steps:
  - name: login
    project: ~/code/auth-api
    document: auth.yaml
    operation: login
    case: valid
    env: dev
    saved_edits: false
    body: {username: "{{username}}"}
    extract:
      token: $.access_token
      session: {from: "header:Set-Cookie", secret: true}
      code: status
    expect:
      status: 200
  - name: create
    project: ../users-api
    operation: createUser
    headers: {Authorization: "Bearer {{token}}"}
    params: {dry: "false"}
    expect:
      status: [200, 201]
      body:
        - {path: $.name, equals: "{{username}}"}
        - {path: $.id, exists: true}
        - {path: $.deleted_at, equals: null}
        - {path: "$['a.b'][0]", exists: false}
  - name: read
    project: /srv/users
    operation: "GET /users/{id}"
    body: null
    continue_on_failure: true
    expect: {status: 2xx}
  - name: raw
    project: /srv/users
    operation: raw
    body: ""
`

func TestParseReadsEveryForm(t *testing.T) {
	w, err := workflow.Parse([]byte(lifecycle), "user-lifecycle.yaml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	login, create, read := w.Steps[0], w.Steps[1], w.Steps[2]
	wantExtract := map[string]workflow.Extract{
		"token":   {From: "$.access_token"},
		"session": {From: "header:Set-Cookie", Secret: true},
		"code":    {From: "status"},
	}
	if !reflect.DeepEqual(login.Extract, wantExtract) {
		t.Errorf("extract = %+v", login.Extract)
	}
	statuses := []workflow.StatusExpect{login.Expect.Status, create.Expect.Status, read.Expect.Status}
	wantStatuses := []workflow.StatusExpect{{Codes: []int{200}}, {Codes: []int{200, 201}}, {Class: 2}}
	if !reflect.DeepEqual(statuses, wantStatuses) {
		t.Errorf("statuses = %+v", statuses)
	}
	if !login.HasBody || create.HasBody || !read.HasBody || read.Body != nil {
		t.Errorf("body presence: %v %v %v %v", login.HasBody, create.HasBody, read.HasBody, read.Body)
	}
	if login.SavedEdits == nil || *login.SavedEdits || create.SavedEdits != nil {
		t.Errorf("saved_edits = %v, %v", login.SavedEdits, create.SavedEdits)
	}
	if null := create.Expect.Body[2]; !null.HasEquals || null.Equals != nil || null.Exists != nil {
		t.Errorf("equals null = %+v", null)
	}
}

func TestSaveRoundTrips(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	want, err := workflow.Parse([]byte(lifecycle), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "flows")
	path, err := workflow.Save(t.Context(), dir, want)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := workflow.Load(t.Context(), dir, want.Name)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Path != path {
		t.Errorf("Path = %q, want %q", got.Path, path)
	}
	got.Path = ""
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\ngot  %+v\nwant %+v", got, want)
	}
}

func TestParseRejects(t *testing.T) {
	step := func(extra string) string {
		return "name: w\nsteps:\n  - name: one\n    project: p\n    operation: op\n" + extra
	}
	cases := map[string]struct{ doc, want string }{
		"empty":             {"", "empty file"},
		"empty step item":   {step("  -\n"), "steps has an empty item"},
		"only empty step":   {"name: w\nsteps:\n  -\n", "steps has an empty item"},
		"two documents":     {step("") + "---\nname: x\n", "only one YAML document"},
		"unknown field":     {step("    retries: 2\n"), "retries"},
		"bad name":          {"name: Bad Name\nsteps: [{name: a, project: p, operation: o}]", "invalid workflow name"},
		"no steps":          {"name: w\n", "at least one step"},
		"no step name":      {"name: w\nsteps: [{project: p, operation: o}]", `step 1 (""): name is required`},
		"no project":        {"name: w\nsteps: [{name: a, operation: o}]", `step 1 ("a"): project is required`},
		"no operation":      {"name: w\nsteps: [{name: a, project: p}]", `step 1 ("a"): operation is required`},
		"duplicate step":    {step("  - {name: one, project: p, operation: o}\n"), `step 2 ("one"): duplicate step name`},
		"bad source":        {step("    extract: {a: body.id}\n"), "extract a: source must be"},
		"empty header":      {step("    extract: {a: 'header:'}\n"), "needs a header name"},
		"wildcard":          {step("    extract: {a: '$.items[*]'}\n"), "unsupported syntax"},
		"extract key":       {step("    extract: {a: {from: status, hidden: true}}\n"), `unknown field "hidden"`},
		"null extract":      {step("    extract: {a: null}\n"), "extract a"},
		"status too high":   {step("    expect: {status: 600}\n"), "not between 100 and 599"},
		"status too low":    {step("    expect: {status: [200, 99]}\n"), "not between 100 and 599"},
		"status empty list": {step("    expect: {status: []}\n"), "empty status list"},
		"status class":      {step("    expect: {status: 9xx}\n"), "status class"},
		"status word":       {step("    expect: {status: ok}\n"), "status must be a code"},
		"check without op":  {step("    expect: {body: [{path: $.a}]}\n"), "exactly one of equals or exists"},
		"check with both":   {step("    expect: {body: [{path: $.a, equals: 1, exists: true}]}\n"), "exactly one of equals or exists"},
		"check no path":     {step("    expect: {body: [{exists: true}]}\n"), "must start with $"},
		"check key":         {step("    expect: {body: [{path: $.a, contains: x}]}\n"), `unknown field "contains"`},
		"date in body":      {step("    body: {on: [2020-01-01]}\n"), "quote dates"},
		"non JSON body":     {step("    body: {1: a}\n"), "body: not representable"},
		"secret var":        {"name: w\nvars: {password: fake-value}\nsteps: [{name: a, project: p, operation: o}]", "vars.password looks like a secret"},
		"secret var prefix": {"name: w\nvars: {token: 'fake {{x}}'}\nsteps: [{name: a, project: p, operation: o}]", "vars.token looks like a secret"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := workflow.Parse([]byte(tc.doc), "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "fake-value") {
				t.Fatalf("error leaks the value: %v", err)
			}
		})
	}
}

func TestParseJoinsEveryProblem(t *testing.T) {
	_, err := workflow.Parse([]byte("name: w\nsteps: [{name: a}, {name: b, project: p}]"), "other.yaml")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		`step 1 ("a"): project is required`,
		`step 1 ("a"): operation is required`,
		`step 2 ("b"): operation is required`,
		`must equal the file name "other"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestProjectDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	w := workflow.Workflow{Path: "/repo/flows/w.yaml"}
	cases := map[string]string{
		"~":            home,
		"~/code/api":   filepath.Join(home, "code", "api"),
		"../api":       "/repo/api",
		"specs":        "/repo/flows/specs",
		"/srv//users/": "/srv/users",
	}
	for project, want := range cases {
		got, err := w.ProjectDir(workflow.Step{Project: project})
		if err != nil || got != want {
			t.Errorf("ProjectDir(%q) = %q, %v; want %q", project, got, err, want)
		}
	}
	if _, err := (workflow.Workflow{}).ProjectDir(workflow.Step{Project: "specs"}); err == nil {
		t.Error("expected an error for a relative project without a file")
	}
}
