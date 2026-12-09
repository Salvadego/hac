package hac

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var paramsBase64Pattern = regexp.MustCompile(`new String\('([A-Za-z0-9+/=]*)'\.decodeBase64\(\)`)

func decodeRenderedParams(t *testing.T, script string) map[string]any {
	t.Helper()
	match := paramsBase64Pattern.FindStringSubmatch(script)
	if match == nil {
		t.Fatalf("no params header in script:\n%s", script)
	}
	raw, err := base64.StdEncoding.DecodeString(match[1])
	if err != nil {
		t.Fatal(err)
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatal(err)
	}
	return params
}

func TestRenderScriptCarriesHostileValuesUnchanged(t *testing.T) {
	// Quotes, $, backslashes and newlines are what broke the old string escaping.
	hostile := "it's \"$1\" ${evil()} \\ \n end"
	script, err := RenderScript("return params.value", map[string]any{"value": hostile})
	if err != nil {
		t.Fatal(err)
	}

	params := decodeRenderedParams(t, script)
	if params["value"] != hostile {
		t.Fatalf("value changed in transit: %q", params["value"])
	}
	if strings.Contains(script, "evil()") {
		t.Fatal("a parameter value leaked into the script as code")
	}
	header, _, found := strings.Cut(script, "return params.value")
	if !found {
		t.Fatal("body missing")
	}
	if strings.Count(header, "\n") != TemplateHeaderLineCount {
		t.Fatalf("header has %d lines, want %d", strings.Count(header, "\n"),
			TemplateHeaderLineCount)
	}
}

func TestTemplateNamesCannotEscapeOverrideDir(t *testing.T) {
	service := NewTemplateService(nil, t.TempDir())
	for _, name := range []string{"../secret", "a/b", "", "UPPER", strings.Repeat("a", 65)} {
		if _, err := service.Source(name); err == nil {
			t.Errorf("name %q should be rejected", name)
		}
	}
}

func TestOverrideDirWinsOverEmbeddedTemplate(t *testing.T) {
	dir := t.TempDir()
	override := "return '{\"overridden\": true}'"
	if err := os.WriteFile(filepath.Join(dir, "ping.groovy"), []byte(override), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "custom.groovy"), []byte("return 1"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := NewTemplateService(nil, dir)
	source, err := service.Source("ping")
	if err != nil {
		t.Fatal(err)
	}
	if source != override {
		t.Fatalf("got embedded ping, want the override")
	}

	names, err := service.List()
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"config_get", "custom", "loggers", "ping"} {
		if !strings.Contains(joined, want) {
			t.Errorf("List() = %v, missing %s", names, want)
		}
	}
}

func TestEmbeddedTemplatesStartWithAContractComment(t *testing.T) {
	service := NewTemplateService(nil, "")
	names, err := service.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no embedded templates")
	}
	for _, name := range names {
		source, err := service.Source(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(source, "// "+name+":") {
			t.Errorf("%s.groovy must start with \"// %s: <what it does>\"", name, name)
		}
		if !strings.Contains(source, "// Returns:") {
			t.Errorf("%s.groovy must document its JSON result with \"// Returns:\"", name)
		}
	}
}

func TestRunDecodesJSONResultAndSendsParams(t *testing.T) {
	fake := newFakeHAC(t)
	fake.scriptResult = `{"properties": {"mail.smtp.port": "25"}, "truncated": false}`
	client := newTestClient(fake, nil, "nimda")

	var out struct {
		Properties map[string]string `json:"properties"`
		Truncated  bool              `json:"truncated"`
	}
	_, err := client.Templates.Run(context.Background(), TemplateRun{
		Name:   "config_get",
		Params: map[string]any{"prefix": "mail.", "limit": 10},
		Commit: false,
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if out.Properties["mail.smtp.port"] != "25" {
		t.Fatalf("decoded result = %+v", out)
	}

	params := decodeRenderedParams(t, fake.lastScript)
	if params["prefix"] != "mail." {
		t.Fatalf("server received params %v", params)
	}
}

func TestGroovyResponseErr(t *testing.T) {
	ok := &GroovyResponse{Result: "1"}
	if err := ok.Err(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	failed := &GroovyResponse{
		Stacktrace: "groovy.lang.MissingPropertyException: No such property: x\n\tat Script1.run",
		Output:     "partial",
	}
	err := failed.Err()
	var scriptError *ScriptError
	if !errors.As(err, &scriptError) {
		t.Fatalf("want *ScriptError, got %T", err)
	}
	if scriptError.Message != "groovy.lang.MissingPropertyException: No such property: x" {
		t.Fatalf("message = %q", scriptError.Message)
	}
	if scriptError.Output != "partial" {
		t.Fatalf("output = %q", scriptError.Output)
	}
}

func TestFlexSearchResponseErr(t *testing.T) {
	ok := &FlexSearchResponse{}
	if err := ok.Err(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	failed := &FlexSearchResponse{Exception: FlexException{
		Message: "type code 'Nope' invalid",
		Cause:   Cause{Message: "type code 'Nope' invalid"},
	}}
	var queryError *QueryError
	if !errors.As(failed.Err(), &queryError) {
		t.Fatal("want *QueryError")
	}
	if queryError.Error() != "query failed: type code 'Nope' invalid" {
		t.Fatalf("error text = %q", queryError.Error())
	}
}
