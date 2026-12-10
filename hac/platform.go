package hac

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Limits shared by the template-backed services. Each one bounds what a single
// call can ask HAC to return.
const (
	listLimitMax         = 10_000
	listLimitDefault     = 200
	tailLinesMax         = 5_000
	propertyKeySizeMax   = 1_024
	propertyValueSizeMax = 64 * 1_024
)

// clampLimit turns a zero limit into the default and rejects anything outside
// 1..listLimitMax, so a caller cannot ask HAC for an unbounded list.
func clampLimit(limit int) (int, error) {
	if limit == 0 {
		return listLimitDefault, nil
	}
	if limit < 0 || limit > listLimitMax {
		return 0, fmt.Errorf("limit must be between 1 and %d, got %d", listLimitMax, limit)
	}
	return limit, nil
}

// postForm sends a form to HAC and returns the status code and body.
func (c *HACClient) postForm(ctx context.Context, path string, form url.Values) (int, string,
	error) {
	resp, err := c.doRequest(ctx, http.MethodPost, path, strings.NewReader(form.Encode()),
		map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Accept":       "application/json",
		})
	if err != nil {
		return 0, "", err
	}
	body, err := readAllBody(resp)
	if err != nil {
		return resp.StatusCode, "", err
	}
	return resp.StatusCode, body, nil
}

// ----------------------------------------------------------------------------
// Configuration properties

// PropertyService reads and changes configuration properties.
//
// Changes made with Set and Delete apply to the running node at runtime only:
// they are not written to local.properties and are lost on restart.
type PropertyService struct {
	client *HACClient
}

func NewPropertyService(c *HACClient) *PropertyService {
	return &PropertyService{client: c}
}

// PropertyQuery selects properties. Empty fields select everything (up to Limit).
type PropertyQuery struct {
	Keys   []string `json:"keys,omitempty"`
	Prefix string   `json:"prefix,omitempty"`
	Regex  string   `json:"regex,omitempty"`
	// Limit is the most properties returned: 0 means 200, the maximum is 10000.
	Limit int `json:"limit"`
}

// PropertyList is the result of a PropertyQuery.
type PropertyList struct {
	Properties map[string]string `json:"properties"`
	// Truncated is true when more properties matched than Limit.
	Truncated bool `json:"truncated"`
}

// List returns the properties matching query.
func (s *PropertyService) List(ctx context.Context, query PropertyQuery) (*PropertyList, error) {
	limit, err := clampLimit(query.Limit)
	if err != nil {
		return nil, err
	}
	query.Limit = limit
	if query.Regex != "" {
		if _, err := regexp.Compile(query.Regex); err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
	}

	var out PropertyList
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "config_get", Params: query},
		&out); err != nil {
		return nil, err
	}
	if out.Properties == nil {
		out.Properties = map[string]string{}
	}
	return &out, nil
}

// Get returns the given keys. Keys that are not set are missing from the map.
func (s *PropertyService) Get(ctx context.Context, keys ...string) (map[string]string, error) {
	if len(keys) == 0 {
		return nil, errors.New("no keys given")
	}
	list, err := s.List(ctx, PropertyQuery{Keys: keys, Limit: len(keys)})
	if err != nil {
		return nil, err
	}
	return list.Properties, nil
}

// Set creates or updates a property. created is true when the key was new.
func (s *PropertyService) Set(ctx context.Context, key, value string) (created bool, err error) {
	if err := validatePropertyKey(key); err != nil {
		return false, err
	}
	if len(value) > propertyValueSizeMax {
		return false, fmt.Errorf("value is %d bytes, the maximum is %d", len(value),
			propertyValueSizeMax)
	}

	status, body, err := s.client.postForm(ctx, "platform/configstore",
		url.Values{"key": {key}, "val": {value}})
	if err != nil {
		return false, fmt.Errorf("set property %s: %w", key, err)
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("set property %s: HAC answered %d: %s", key, status,
			htmlTitle(body))
	}

	var result struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		return false, fmt.Errorf("set property %s: unexpected answer %.200q", key, body)
	}
	switch result.Action {
	case "create":
		return true, nil
	case "update":
		return false, nil
	default:
		return false, fmt.Errorf("set property %s: unexpected action %q", key, result.Action)
	}
}

// Delete removes a property. HAC answers 400 for a key it does not know.
func (s *PropertyService) Delete(ctx context.Context, key string) error {
	if err := validatePropertyKey(key); err != nil {
		return err
	}
	status, body, err := s.client.postForm(ctx, "platform/configdelete", url.Values{"key": {key}})
	if err != nil {
		return fmt.Errorf("delete property %s: %w", key, err)
	}
	if status == http.StatusBadRequest {
		return fmt.Errorf("delete property %s: no such property", key)
	}
	if status != http.StatusOK {
		return fmt.Errorf("delete property %s: HAC answered %d: %s", key, status, htmlTitle(body))
	}
	return nil
}

// validatePropertyKey applies HAC's own rule (no whitespace) plus a size bound.
func validatePropertyKey(key string) error {
	if key == "" {
		return errors.New("property key is empty")
	}
	if len(key) > propertyKeySizeMax {
		return fmt.Errorf("property key is %d bytes, the maximum is %d", len(key),
			propertyKeySizeMax)
	}
	if strings.ContainsAny(key, " \t\r\n\v\f") {
		return fmt.Errorf("property key %q contains whitespace", key)
	}
	return nil
}

// ----------------------------------------------------------------------------
// Type system

// TypeSystemService reads the type system of the running platform.
type TypeSystemService struct {
	client *HACClient
}

func NewTypeSystemService(c *HACClient) *TypeSystemService {
	return &TypeSystemService{client: c}
}

// TypeQuery selects types by code.
type TypeQuery struct {
	// Prefix matches the start of the code, ignoring case.
	Prefix string `json:"prefix,omitempty"`
	Regex  string `json:"regex,omitempty"`
	// Limit is the most types returned: 0 means 200, the maximum is 10000.
	Limit int `json:"limit"`
}

// TypeSummary is one entry of a type list.
type TypeSummary struct {
	Code string `json:"code"`
	// Kind is the meta type: ComposedType, EnumerationMetaType, RelationMetaType, ...
	Kind      string `json:"kind"`
	Supertype string `json:"supertype"`
	Abstract  bool   `json:"abstract"`
}

type TypeList struct {
	Types     []TypeSummary `json:"types"`
	Truncated bool          `json:"truncated"`
}

// TypeAttribute describes one attribute of a type, inherited ones included.
type TypeAttribute struct {
	Qualifier string `json:"qualifier"`
	Type      string `json:"type"`
	// ElementType is what a collection or map attribute holds; empty otherwise.
	ElementType string `json:"elementType,omitempty"`
	DeclaredIn  string `json:"declaredIn"`
	Unique      bool   `json:"unique"`
	Optional    bool   `json:"optional"`
	Localized   bool   `json:"localized"`
	Readable    bool   `json:"readable"`
	Writable    bool   `json:"writable"`
	Initial     bool   `json:"initial"`
	PartOf      bool   `json:"partOf"`
	// Persistence is "property" (a column), "relation", "dynamic" (an attribute
	// handler) or "jalo" (computed in jalo code).
	Persistence string `json:"persistence"`
	Column      string `json:"column"`
}

// TypeInfo describes one type.
type TypeInfo struct {
	Code       string          `json:"code"`
	Kind       string          `json:"kind"`
	Supertype  string          `json:"supertype"`
	Abstract   bool            `json:"abstract"`
	Table      string          `json:"table"`
	JaloClass  string          `json:"jaloclass"`
	Subtypes   []string        `json:"subtypes"`
	Values     []string        `json:"values,omitempty"`
	Attributes []TypeAttribute `json:"attributes"`
}

// List returns the types matching query, sorted by code.
func (s *TypeSystemService) List(ctx context.Context, query TypeQuery) (*TypeList, error) {
	limit, err := clampLimit(query.Limit)
	if err != nil {
		return nil, err
	}
	query.Limit = limit
	if query.Regex != "" {
		if _, err := regexp.Compile(query.Regex); err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
	}
	var out TypeList
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "type_list", Params: query},
		&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Get describes the type with the given code.
func (s *TypeSystemService) Get(ctx context.Context, code string) (*TypeInfo, error) {
	if code == "" {
		return nil, errors.New("type code is empty")
	}
	var out TypeInfo
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "type_info",
		Params: map[string]any{"code": code}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ----------------------------------------------------------------------------
// Cronjobs

// CronJobService lists, starts and aborts cronjobs and reads their logs.
type CronJobService struct {
	client *HACClient
}

func NewCronJobService(c *HACClient) *CronJobService {
	return &CronJobService{client: c}
}

// CronJobQuery selects cronjobs.
type CronJobQuery struct {
	// Code matches part of the code, ignoring case.
	Code string `json:"code,omitempty"`
	// Status is a CronJobStatus code such as RUNNING, FINISHED or ABORTED.
	Status string `json:"status,omitempty"`
	// Limit is the most cronjobs returned: 0 means 200, the maximum is 10000.
	Limit int `json:"limit"`
}

type CronJob struct {
	Code      string   `json:"code"`
	Job       string   `json:"job"`
	Status    string   `json:"status"`
	Result    string   `json:"result"`
	Active    bool     `json:"active"`
	StartTime string   `json:"startTime"`
	EndTime   string   `json:"endTime"`
	NodeID    *int     `json:"nodeID"`
	Triggers  []string `json:"triggers"`
}

type CronJobList struct {
	CronJobs  []CronJob `json:"cronjobs"`
	Truncated bool      `json:"truncated"`
}

// CronJobLogs holds the last lines of a cronjob's log.
type CronJobLogs struct {
	Code string `json:"code"`
	// Source is "logfile" (the newest log file), "joblogs" (log entries in the
	// database) or "none".
	Source    string   `json:"source"`
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated"`
	// Note explains why a log file was skipped, e.g. its data is missing.
	Note string `json:"note"`
}

// List returns the cronjobs matching query, sorted by code.
func (s *CronJobService) List(ctx context.Context, query CronJobQuery) (*CronJobList, error) {
	limit, err := clampLimit(query.Limit)
	if err != nil {
		return nil, err
	}
	query.Limit = limit
	var out CronJobList
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "cronjobs", Params: query},
		&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Run starts a cronjob asynchronously. It fails when the cronjob is already running.
func (s *CronJobService) Run(ctx context.Context, code string) error {
	return s.action(ctx, "cronjob_run", code)
}

// Abort asks a running cronjob to stop at its next abort check.
func (s *CronJobService) Abort(ctx context.Context, code string) error {
	return s.action(ctx, "cronjob_abort", code)
}

func (s *CronJobService) action(ctx context.Context, template, code string) error {
	if code == "" {
		return errors.New("cronjob code is empty")
	}
	// Commit: starting or aborting a cronjob changes its state, which a
	// rolled-back script would undo.
	_, err := s.client.Templates.Run(ctx, TemplateRun{Name: template,
		Params: map[string]any{"code": code}, Commit: true}, nil)
	return err
}

// Logs returns up to lines (1..5000) of the cronjob's newest log.
func (s *CronJobService) Logs(ctx context.Context, code string, lines int) (*CronJobLogs, error) {
	if code == "" {
		return nil, errors.New("cronjob code is empty")
	}
	if lines < 1 || lines > tailLinesMax {
		return nil, fmt.Errorf("lines must be between 1 and %d, got %d", tailLinesMax, lines)
	}
	var out CronJobLogs
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "cronjob_logs",
		Params: map[string]any{"code": code, "lines": lines}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ----------------------------------------------------------------------------
// Loggers and log files

// LoggerInfo is a configured logger and its effective level.
type LoggerInfo struct {
	Name   string `json:"name"`
	Level  string `json:"level"`
	Parent string `json:"parent"`
}

// Loggers lists the configured loggers whose name starts with prefix. Unlike
// GetCurrentLoggers it changes nothing on the server.
func (s *LogService) Loggers(ctx context.Context, prefix string) ([]LoggerInfo, error) {
	var out struct {
		Loggers []LoggerInfo `json:"loggers"`
	}
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "loggers",
		Params: map[string]any{"prefix": prefix}}, &out); err != nil {
		return nil, err
	}
	return out.Loggers, nil
}

type LogFile struct {
	// Path is relative to the log directory.
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

type LogFiles struct {
	Dir       string    `json:"dir"`
	Files     []LogFile `json:"files"`
	Truncated bool      `json:"truncated"`
}

// Files lists the *.log files under HYBRIS_LOG_DIR, newest first.
func (s *LogService) Files(ctx context.Context, limit int) (*LogFiles, error) {
	limit, err := clampLimit(limit)
	if err != nil {
		return nil, err
	}
	var out LogFiles
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "log_files",
		Params: map[string]any{"limit": limit}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LogTailRequest reads the end of a log file, or what was added since Offset.
type LogTailRequest struct {
	// File is relative to HYBRIS_LOG_DIR; empty means the newest tomcat console log.
	File string `json:"file,omitempty"`
	// Lines is how many lines to return when Offset is nil (1..5000).
	Lines int `json:"lines"`
	// Offset continues from a previous LogTail.Offset.
	Offset *int64 `json:"offset,omitempty"`
}

type LogTail struct {
	File   string   `json:"file"`
	Size   int64    `json:"size"`
	Offset int64    `json:"offset"`
	Lines  []string `json:"lines"`
	// Reset is true when the file shrank (rotated or truncated) since Offset.
	Reset bool `json:"reset"`
	// More is true when more data follows Offset already: call again at once.
	More bool `json:"more"`
}

// Tail reads at most 1 MiB of a log file per call.
func (s *LogService) Tail(ctx context.Context, req LogTailRequest) (*LogTail, error) {
	if req.Lines < 1 || req.Lines > tailLinesMax {
		return nil, fmt.Errorf("lines must be between 1 and %d, got %d", tailLinesMax, req.Lines)
	}
	if req.Offset != nil && *req.Offset < 0 {
		return nil, fmt.Errorf("offset must not be negative, got %d", *req.Offset)
	}
	var out LogTail
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "log_tail", Params: req},
		&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ----------------------------------------------------------------------------
// Items

// ItemService loads items by PK.
type ItemService struct {
	client *HACClient
}

func NewItemService(c *HACClient) *ItemService {
	return &ItemService{client: c}
}

// Item is an item's readable attributes rendered as strings: a reference reads
// "Type pk", a collection is a list of at most 20 entries.
type Item struct {
	PK         string         `json:"pk"`
	Type       string         `json:"type"`
	Attributes map[string]any `json:"attributes"`
}

var pkPattern = regexp.MustCompile(`^\d{1,19}$`)

// Get loads the item with the given PK.
func (s *ItemService) Get(ctx context.Context, pk string) (*Item, error) {
	if !pkPattern.MatchString(pk) {
		return nil, fmt.Errorf("pk must be a number, got %q", pk)
	}
	var out Item
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "item_get",
		Params: map[string]any{"pk": pk}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
