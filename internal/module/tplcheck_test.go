package module

import (
	"strings"
	"testing"
)

// The two payloads from the review that motivated the check: printf
// amplification (hundreds of MB allocated before a byte reaches Render's
// boundedWriter) and unbounded recursion through {{define}}/{{template}}.
const (
	amplifyPrompt = `{{$a := .Feeds.diff}}{{$b := printf "%s%s" $a $a}}{{$a = $b}}{{$b := printf "%s%s" $a $a}}{{$a}}`
	recursePrompt = `{{define "d"}}{{with .Params}}{{template "d" .}}{{template "d" .}}{{end}}{{end}}{{template "d" .}}`
)

func TestParseSpecRejectsTemplateFunctions(t *testing.T) {
	spec := func(prompt string) string {
		return "id = \"m\"\nname = \"M\"\nenabled = true\nprompt = '''" + prompt + "'''\nfeeds = [\"churn\"]\n"
	}
	ok := []string{
		"{{.Params.x}} and {{.Refs.from}}",
		"{{if .Feeds.diff}}{{.Feeds.diff}}{{else}}(none){{end}}",
		"{{range .Feeds}}{{.}}{{end}} {{with .Params.x}}{{.}}{{end}}",
		"{{- .Params.x -}} {{/* a comment */}} {{if .Params.x}}a{{else if .Params.y}}b{{end}}",
	}
	for _, p := range ok {
		if _, err := parseSpec([]byte(spec(p))); err != nil {
			t.Errorf("field-only prompt %q must parse: %v", p, err)
		}
	}
	bad := map[string]string{
		amplifyPrompt:                             "not allowed",
		recursePrompt:                             "nested template",
		`{{$x := .Params.x}}{{$x}}`:               "variable",
		`{{len .Feeds}}`:                          "function \"len\"",
		`{{.Feeds.diff | printf "%s"}}`:           "function \"printf\"",
		`{{template "x"}}`:                        "template",
		`{{if eq .Params.x "a"}}yes{{end}}`:       "function \"eq\"",
		`{{range $i, $e := .Feeds}}{{$e}}{{end}}`: "variable",
	}
	for p, want := range bad {
		_, err := parseSpec([]byte(spec(p)))
		if err == nil {
			t.Errorf("prompt %q must be refused", p)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("prompt %q: error should mention %q, got %v", p, want, err)
		}
	}
}

// Render re-checks on its own: a Spec built without parseSpec (a future
// caller, a test) must still be unable to execute a computing template.
func TestRenderRefusesTemplateFunctions(t *testing.T) {
	for _, p := range []string{amplifyPrompt, recursePrompt} {
		s := &Spec{ID: "m", Name: "M", Prompt: p, Kind: "markdown"}
		if _, err := Render(s, PromptData{Feeds: map[string]string{"diff": "x"}}); err == nil {
			t.Errorf("Render must refuse %q", p)
		} else if !strings.Contains(err.Error(), "not allowed") && !strings.Contains(err.Error(), "nested template") {
			t.Errorf("Render error should name the refusal, got %v", err)
		}
	}
}
