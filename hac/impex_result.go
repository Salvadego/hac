package hac

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/anaskhan96/soup"
)

// ImpexResult is what HAC reports after an impex import or validation.
type ImpexResult struct {
	// Level is HAC's data-level: "notice" on success, "error" on failure.
	Level string
	// Message is HAC's one-line summary (data-result).
	Message string
	// Details holds the lines HAC could not import, with the reason appended
	// to each one. Empty on success.
	Details string
}

// ImpexError is a failed impex import or validation.
type ImpexError struct {
	Message string
	Details string
}

func (e *ImpexError) Error() string {
	if e.Details == "" {
		return "impex failed: " + e.Message
	}
	return "impex failed: " + e.Message + "\n" + e.Details
}

// Err returns an *ImpexError when HAC reported the level "error".
func (r *ImpexResult) Err() error {
	if r == nil {
		return fmt.Errorf("no impex result")
	}
	if r.Level != "error" {
		return nil
	}
	return &ImpexError{Message: r.Message, Details: r.Details}
}

// HAC renamed these elements in 2211.20, so each list holds the old and new ids.
var (
	impexImportResultIDs   = []string{"impexResult", "impexResultSuccess", "impexResultFailed"}
	impexValidateResultIDs = []string{"validationResultMsg", "validationValidResultMsg",
		"validationInvalidResultMsg"}
)

// ImportResult runs an impex script through console/impex/import.
func (s *ImpexService) ImportResult(ctx context.Context, q ImpexImportRequest) (*ImpexResult,
	error) {
	return s.postImpexForm(ctx, "console/impex/import", q, impexImportResultIDs)
}

// Validate checks an impex script through console/impex/import/validate
// without importing anything.
func (s *ImpexService) Validate(ctx context.Context, q ImpexImportRequest) (*ImpexResult,
	error) {
	return s.postImpexForm(ctx, "console/impex/import/validate", q, impexValidateResultIDs)
}

func (s *ImpexService) postImpexForm(
	ctx context.Context,
	path string,
	q ImpexImportRequest,
	resultIDs []string,
) (*ImpexResult, error) {
	q = applyDefaults(q)
	form := s.client.buildForm(q)

	resp, err := s.client.doRequest(ctx, http.MethodPost, path,
		strings.NewReader(form.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if err != nil {
		return nil, err
	}

	body, err := readAllBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s: %s", path, resp.Status, htmlTitle(body))
	}
	return parseImpexResult(body, resultIDs)
}

// parseImpexResult reads the first result element HAC rendered, plus the
// failed-lines box when there is one.
func parseImpexResult(body string, resultIDs []string) (*ImpexResult, error) {
	doc := soup.HTMLParse(body)
	if doc.Error != nil {
		return nil, fmt.Errorf("parse impex response: %w", doc.Error)
	}

	for _, id := range resultIDs {
		element := doc.Find("span", "id", id)
		if element.Error != nil {
			continue
		}
		attributes := element.Attrs()
		level, hasLevel := attributes["data-level"]
		if !hasLevel {
			continue
		}

		result := &ImpexResult{
			Level:   level,
			Message: strings.TrimSpace(attributes["data-result"]),
		}
		details := doc.Find("div", "class", "impexResult")
		if details.Error == nil {
			result.Details = strings.TrimSpace(details.FullText())
		}
		return result, nil
	}
	return nil, fmt.Errorf("no impex result in the response (%s)", htmlTitle(body))
}
