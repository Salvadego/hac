package hac

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

type GroovyService struct {
	client *HACClient
}

func NewGroovyService(c *HACClient) *GroovyService {
	return &GroovyService{client: c}
}

func (s *GroovyService) Execute(
	ctx context.Context,
	q GroovyRequest,
) (*GroovyResponse, error) {

	q = applyDefaults(q)
	form := s.client.buildForm(q)

	headers := map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	}

	resp, err := s.client.doRequest(
		ctx,
		http.MethodPost,
		"console/scripting/execute",
		strings.NewReader(form.Encode()),
		headers,
	)
	if err != nil {
		return nil, err
	}

	body, err := readAllBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("scripting console answered %s: %s", resp.Status,
			htmlTitle(body))
	}

	var out GroovyResponse
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		return nil, fmt.Errorf("decode groovy response: %w", err)
	}

	return &out, nil
}

var htmlTitlePattern = regexp.MustCompile(`(?is)<title>\s*(.*?)\s*</title>`)

// htmlTitle extracts an error page's title, which is where HAC puts the reason.
func htmlTitle(body string) string {
	match := htmlTitlePattern.FindStringSubmatch(body)
	if match == nil {
		return "no details in the response"
	}
	return match[1]
}
