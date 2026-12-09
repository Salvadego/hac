package hac

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed templates/*.groovy
var embeddedTemplates embed.FS

// templateNamePattern keeps template names to plain file names, so a name can
// never escape the override directory.
var templateNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// templateParamsSizeMax bounds the encoded parameters placed in a script.
const templateParamsSizeMax = 1 << 20

// TemplateHeaderLineCount is the number of lines Render puts before the
// template body. Subtract it from line numbers in Groovy stacktraces.
const TemplateHeaderLineCount = 3

// TemplateService runs Groovy templates: scripts kept as files, which receive
// their parameters as a `params` map and return a JSON string.
//
// Parameters travel as Base64-encoded JSON, so no value ever needs escaping and
// no value can change the script's code.
type TemplateService struct {
	client      *HACClient
	overrideDir string
}

func NewTemplateService(c *HACClient, overrideDir string) *TemplateService {
	return &TemplateService{client: c, overrideDir: overrideDir}
}

// List returns the names of all available templates, embedded and overrides.
func (s *TemplateService) List() ([]string, error) {
	names := map[string]bool{}

	entries, err := fs.ReadDir(embeddedTemplates, "templates")
	if err != nil {
		return nil, fmt.Errorf("read embedded templates: %w", err)
	}
	for _, entry := range entries {
		names[strings.TrimSuffix(entry.Name(), ".groovy")] = true
	}

	if s.overrideDir != "" {
		overrides, err := os.ReadDir(s.overrideDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read template dir: %w", err)
		}
		for _, entry := range overrides {
			name := strings.TrimSuffix(entry.Name(), ".groovy")
			if entry.IsDir() {
				continue
			}
			if !strings.HasSuffix(entry.Name(), ".groovy") {
				continue
			}
			if templateNamePattern.MatchString(name) {
				names[name] = true
			}
		}
	}

	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	sort.Strings(list)
	return list, nil
}

// Source returns a template's body. A file of the same name in the override
// directory wins over the embedded template.
func (s *TemplateService) Source(name string) (string, error) {
	if !templateNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	file := name + ".groovy"

	if s.overrideDir != "" {
		data, err := os.ReadFile(filepath.Join(s.overrideDir, file))
		if err == nil {
			return string(data), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("read template override: %w", err)
		}
	}

	data, err := embeddedTemplates.ReadFile("templates/" + file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("template %q not found", name)
	}
	if err != nil {
		return "", fmt.Errorf("read embedded template: %w", err)
	}
	return string(data), nil
}

// Render returns the complete script: a header that decodes params, then the body.
func (s *TemplateService) Render(name string, params any) (string, error) {
	body, err := s.Source(name)
	if err != nil {
		return "", err
	}
	return RenderScript(body, params)
}

// RenderScript prefixes any Groovy script with the params header, so ad-hoc
// scripts get the same safe parameter passing as templates.
func RenderScript(body string, params any) (string, error) {
	if params == nil {
		params = map[string]any{}
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("encode template params: %w", err)
	}
	if len(encoded) > templateParamsSizeMax {
		return "", fmt.Errorf("template params are %d bytes, more than %d", len(encoded),
			templateParamsSizeMax)
	}

	paramsBase64 := base64.StdEncoding.EncodeToString(encoded)
	header := "// --- hac template header: params come from Base64-encoded JSON ---\n" +
		"def params = new groovy.json.JsonSlurper().parseText(" +
		"new String('" + paramsBase64 + "'.decodeBase64(), 'UTF-8'))\n" +
		"// --- end of header ---\n"
	if strings.Count(header, "\n") != TemplateHeaderLineCount {
		panic("hac: template header line count changed without updating the constant")
	}
	return header + body, nil
}

// TemplateRun says how to run a template.
type TemplateRun struct {
	Name   string
	Params any
	// Commit persists changes. When false the script runs in a transaction that is
	// rolled back.
	Commit bool
}

// Run executes a template and decodes its JSON result into out (skipped when out
// is nil). A Groovy exception is returned as a *ScriptError.
func (s *TemplateService) Run(ctx context.Context, run TemplateRun, out any) (*GroovyResponse,
	error) {
	script, err := s.Render(run.Name, run.Params)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Groovy.Execute(ctx, GroovyRequest{
		Script:     script,
		ScriptType: ScriptGroovy,
		Commit:     run.Commit,
	})
	if err != nil {
		return nil, fmt.Errorf("run template %s: %w", run.Name, err)
	}
	if err := resp.Err(); err != nil {
		return resp, fmt.Errorf("template %s: %w", run.Name, err)
	}

	if out == nil {
		return resp, nil
	}
	if err := json.Unmarshal([]byte(resp.Result), out); err != nil {
		return resp, fmt.Errorf("template %s returned something that is not the expected "+
			"JSON (%w): %.200q", run.Name, err, resp.Result)
	}
	return resp, nil
}
