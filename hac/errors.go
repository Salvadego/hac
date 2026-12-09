package hac

import (
	"fmt"
	"strings"
)

// ScriptError is a Groovy (or other script) exception reported by HAC. The
// request itself succeeded; the script failed.
type ScriptError struct {
	// Message is the first line of the stacktrace, usually "Type: message".
	Message    string
	Stacktrace string
	// Output is whatever the script printed before it failed.
	Output string
}

func (e *ScriptError) Error() string {
	return "script failed: " + e.Message
}

// Err returns a *ScriptError when HAC reported a stacktrace, and nil otherwise.
func (r *GroovyResponse) Err() error {
	if r == nil {
		return fmt.Errorf("no script response")
	}
	if strings.TrimSpace(r.Stacktrace) == "" {
		return nil
	}

	message, _, _ := strings.Cut(strings.TrimSpace(r.Stacktrace), "\n")
	return &ScriptError{
		Message:    strings.TrimSpace(message),
		Stacktrace: r.Stacktrace,
		Output:     r.Output,
	}
}

// QueryError is a FlexibleSearch or SQL error reported by HAC.
type QueryError struct {
	Message string
	Cause   string
}

func (e *QueryError) Error() string {
	if e.Cause == "" {
		return "query failed: " + e.Message
	}
	if e.Cause == e.Message {
		return "query failed: " + e.Message
	}
	return "query failed: " + e.Message + ": " + e.Cause
}

// Err returns a *QueryError when HAC reported an exception, and nil otherwise.
func (r *FlexSearchResponse) Err() error {
	if r == nil {
		return fmt.Errorf("no query response")
	}
	if r.Exception.Message == "" {
		return nil
	}
	return &QueryError{Message: r.Exception.Message, Cause: r.Exception.Cause.Message}
}
