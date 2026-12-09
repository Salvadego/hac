# HAC SDK Client for Go

A Go client for **SAP Hybris Administration Console (HAC)** that allows you to
authenticate, run FlexibleSearch queries, execute scripts, and handle Impex
imports/exports.

## Features

* Authentication (login/logout)
* FlexibleSearch query execution
* Groovy/JavaScript/Beanshell script execution
* Impex import/export and type/attribute fetching
* PK analysis

## Installation

```bash
go get github.com/Salvadego/hac/hac
```

## Usage

```go
package main

import (
	"context"
	"fmt"

	"github.com/Salvadego/hac/hac"
)

func main() {
	ctx := context.Background()

	cfg := &hac.Config{
		BaseURL:       "https://localhost:9002/hac",
		Username:      "admin",
		Password:      "nimda",
		SkipTLSVerify: true,
	}

	client := hac.NewClient(cfg)

	if err := client.Auth.Login(ctx); err != nil {
		panic(err)
	}

	fmt.Println("Logged in successfully!")
}
```

---

## Sessions, re-login and profiles

```go
// Build a client from a HyCLI profile (~/.config/hycli/config.yaml).
file, err := profile.Load("")          // "" = default path
p, err := file.Profile("")              // "" = defaultClient
client, err := p.NewClient(ctx)         // file session store + template overrides enabled

// Reuse the stored session when there is one; log in otherwise. No network call
// when a stored session exists.
err = client.Auth.EnsureSession(ctx)
```

* Sessions (cookies + CSRF) are stored per base URL and user in
  `$state/sessions/*.json` (mode 0600) and ignored after 12h.
* When HAC answers 401/403/405 or redirects to `/login`, the client logs in again
  once and repeats the request. Concurrent requests share that single re-login.
  Turn it off with `Config.DisableAutoRelogin`.
* Client entries accept `passwordCmd` (stdout is the password), `timeout` (`"5m"`) and
  `skipTLSVerify` (defaults to `true` when absent).

## Groovy templates

```go
var out struct{ Properties map[string]string `json:"properties"` }
_, err := client.Templates.Run(ctx, hac.TemplateRun{
	Name:   "config_get",
	Params: map[string]any{"prefix": "mail.", "limit": 50},
	Commit: false,
}, &out)
```

* Templates live in `hac/templates/*.groovy` (embedded). A file with the same name in
  `Config.TemplateDir` (`$data/templates` for profiles) overrides one.
* Parameters reach the script as `params`, decoded from Base64 JSON, so values never
  need escaping and cannot become code. `hac.RenderScript` does the same for any script.
* A template starts with `// <name>: <what it does>`, documents `Params:` and `Returns:`,
  and returns `JsonOutput.toJson(...)`. Throw an `Exception` for bad input: an
  `assert` failure is an `Error`, which HAC turns into an HTML error page.
* Shipped: `ping`, `config_get`, `loggers`.

## Errors

`GroovyResponse.Err()` returns a `*ScriptError` when HAC reported a stacktrace, and
`FlexSearchResponse.Err()` returns a `*QueryError` when the query failed.

---

## FlexibleSearch Example

```go
resp, err := client.Flex.Execute(ctx, hac.FlexQuery{
	// SQLQuery: "SELECT item_t0.PK, item_t0.p_sapordercode FROM orders item_t0", // Works too
	FlexibleSearchQuery: "SELECT {pk}, {sapOrderCode} FROM {Order}",
	User:     cfg.Username,
	MaxCount: 10,
}, nil)

if err != nil {
	panic(err)
}

fmt.Println("Raw SQL: ", resp.Query) // you can also see the raw SQL query
for _, row := range resp.ResultList {
	fmt.Println(row)
}
```

---

## Groovy Script Example

```go
script := `
print 'Hello from HAC Go client'
return 42
`

resp, err := client.Groovy.Execute(ctx, hac.GroovyRequest{
	Script:     script,
	ScriptType: hac.ScriptGroovy,
})

if err != nil {
	panic(err)
}

fmt.Println("Output:", resp.Output)
fmt.Println("Result:", resp.Result)
fmt.Println("Stacktrace:", resp.Stacktrace)
```

---

## Impex Import Example

```go
script := `
INSERT_UPDATE Product;code[unique=true];name[lang=en]
; testProduct ; Test Product
`

result, err := client.Impex.Import(ctx, hac.ImpexImportRequest{
	ScriptContent: script,
})

if err != nil {
	panic(err)
}

fmt.Println("Impex import result:", result)
```

---

## Impex Export Example

```go
exportScript := `
INSERT_UPDATE Customer;uid[unique=true];name
"#% impex.exportItemsFlexibleSearch(""SELECT {c.pk} FROM {Customer AS c}"");"
`

result, downloadURL, err := client.Impex.Export(ctx, hac.ImpexExportRequest{
	ScriptContent: exportScript,
})

if err != nil {
	panic(err)
}

fmt.Println("Export result:", result)
fmt.Println("Download URL:", downloadURL)

// You can also download the export zip file and save it to a file
zipBytes, err := client.Impex.DownloadExportZip(downloadURL)
if err != nil {
	panic(err)
}
fmt.Printf("Zip bytes: %d\n", len(zipBytes))

// save to file
filename := "export.zip"
err = os.WriteFile(filename, zipBytes, 0644)
if err != nil {
	panic(err)
}

```

---

## PK Analyzer Example

```go
pkResp, err := client.PKA.Analyze(ctx, hac.PKAnalyzeRequest{
	PKString: "1",
})

if err != nil {
	panic(err)
}

fmt.Printf("PK details: %+v\n", pkResp)
```

---

## Notes

* The client automatically handles CSRF tokens and session cookies.
- For more examples, you can check the `examples/` folder.

---
