package hac

// The fixtures below are trimmed copies of what a 2211 HAC renders after an
// impex import or validation.

import (
	"errors"
	"strings"
	"testing"
)

const importSucceededPage = `<html><head><title>hac</title></head><body>
<span id="impexResult" data-level="notice"
      data-result="Import finished successfully">
</span></body></html>`

const importFailedPage = `<html><head><title>hac</title></head><body>
<span id="impexResult" data-level="error"
      data-result="Import has encountered problems.">
</span>
<div class="box impexResult quiet">
<pre>
INSERT_UPDATE NoSuchType;code[unique=true];# unknown type &#039;NoSuchType&#039; in header
,,,,unknown type &#039;NoSuchType&#039; in header;x
</pre>
</div></body></html>`

const validationFailedPage = `<html><body>
<div id="validationResult" class="marginBottom">
<span id="validationResultMsg" data-level="error"
      data-result="Import script is invalid: unknown type &#39;NoSuchType&#39;">
</span></div></body></html>`

func TestParseImportSuccess(t *testing.T) {
	result, err := parseImpexResult(importSucceededPage, impexImportResultIDs)
	if err != nil {
		t.Fatal(err)
	}
	if result.Message != "Import finished successfully" {
		t.Fatalf("message = %q", result.Message)
	}
	if err := result.Err(); err != nil {
		t.Fatalf("success reported as error: %v", err)
	}
	if result.Details != "" {
		t.Fatalf("details on success: %q", result.Details)
	}
}

func TestParseImportFailureKeepsFailedLines(t *testing.T) {
	result, err := parseImpexResult(importFailedPage, impexImportResultIDs)
	if err != nil {
		t.Fatal(err)
	}
	var impexError *ImpexError
	if !errors.As(result.Err(), &impexError) {
		t.Fatal("want *ImpexError")
	}
	if !strings.Contains(impexError.Details, "unknown type 'NoSuchType'") {
		t.Fatalf("details = %q", impexError.Details)
	}
}

func TestParseValidationFailure(t *testing.T) {
	result, err := parseImpexResult(validationFailedPage, impexValidateResultIDs)
	if err != nil {
		t.Fatal(err)
	}
	if result.Level != "error" {
		t.Fatalf("level = %q", result.Level)
	}
	if result.Message != "Import script is invalid: unknown type 'NoSuchType'" {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestParseMissingResultIsAnError(t *testing.T) {
	_, err := parseImpexResult("<html><title>Login</title></html>", impexImportResultIDs)
	if err == nil {
		t.Fatal("want an error when the page has no result")
	}
}
