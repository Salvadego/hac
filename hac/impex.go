package hac

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"

	"github.com/anaskhan96/soup"
)

type ImpexService struct {
	client *HACClient
}

func NewImpexService(c *HACClient) *ImpexService {
	return &ImpexService{client: c}
}

// Import runs an impex script and returns HAC's result message. Use
// ImportResult to also learn whether the import failed and why.
func (s *ImpexService) Import(
	ctx context.Context,
	q ImpexImportRequest,
) (string, error) {
	result, err := s.ImportResult(ctx, q)
	if err != nil {
		return "", err
	}
	return result.Message, nil
}

func (s *ImpexService) FetchTypeAndAttributes(t TypeAttributesRequest) (*TypeAttributesResponse, error) {
	form := s.client.buildForm(t)

	req, err := s.client.doRequest(
		context.Background(),
		http.MethodPost,
		"console/impex/typeAndAttributes",
		strings.NewReader(form.Encode()),
		map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
		},
	)
	if err != nil {
		return nil, err
	}

	body, err := readAllBody(req)
	if err != nil {
		return nil, err
	}

	var out TypeAttributesResponse
	if e := json.Unmarshal([]byte(body), &out); e != nil {
		return nil, fmt.Errorf("decode failed: %w body: %s", e, body)
	}
	return &out, nil
}

func (s *ImpexService) Export(ctx context.Context, q ImpexExportRequest) (string, string, error) {
	q = applyDefaults(q)
	form := s.client.buildForm(q)

	resp, err := s.client.doRequest(
		ctx,
		http.MethodPost,
		"console/impex/export",
		strings.NewReader(form.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
	)

	if err != nil {
		return "", "", fmt.Errorf("failed to execute impex export: %w", err)
	}

	body, err := readAllBody(resp)
	if err != nil {
		return "", "", err
	}

	doc := soup.HTMLParse(string(body))
	if doc.Error != nil {
		return "", "", doc.Error
	}

	resultTag := doc.Find("span", "id", "impexResult")

	if resultTag.Error != nil {
		return "", "", fmt.Errorf("missing impexResult tag")
	}

	result := resultTag.Attrs()["data-result"]

	parent := doc.Find("div", "id", "downloadExportResultData")
	if parent.Error != nil {
		return result, "", fmt.Errorf("missing downloadExportResultData container")
	}

	link := parent.Find("a")
	if link.Error != nil {
		return result, "", fmt.Errorf("missing download link inside container")
	}

	href, ok := link.Attrs()["href"]

	if !ok || href == "" {
		return result, "", fmt.Errorf("download link missing href attribute")
	}

	return result, href, nil
}

func (s *ImpexService) DownloadExportZip(downloadPath string) ([]byte, error) {
	base := s.client.baseURL
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}

	full := base + "console/impex/" + downloadPath

	req, err := http.NewRequest(http.MethodGet, full, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Referer", base+"console/impex/export")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("User-Agent", s.client.userAgent)
	if csrf := s.client.getCSRF(); csrf != "" {
		req.Header.Set("X-CSRF-TOKEN", csrf)
	}

	resp, err := s.client.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "zip") && !strings.Contains(ct, "octet-stream") {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("not zip. status %d body:\n%s", resp.StatusCode, b)
	}

	return io.ReadAll(resp.Body)
}

// UploadZip imports a zip of impex files and returns HAC's result message. Use
// UploadZipResult to also learn whether the import failed and why.
func (s *ImpexService) UploadZip(
	ctx context.Context,
	req UploadFileRequest,
	filename string,
	fileData []byte,
) (string, error) {
	result, err := s.UploadZipResult(ctx, req, filename, fileData)
	if err != nil {
		return "", err
	}
	return result.Message, nil
}

// UploadZipResult imports a zip of impex files through console/impex/import/upload.
func (s *ImpexService) UploadZipResult(
	ctx context.Context,
	req UploadFileRequest,
	filename string,
	fileData []byte,
) (*ImpexResult, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fields := [][2]string{
		{"encoding", req.Encoding},
		{"validationEnum", req.Validation},
		{"maxThreads", req.MaxThreads},
		{"legacyMode", req.LegacyMode},
		{"enableCodeExecution", req.EnableCodeExecution},
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return nil, fmt.Errorf("write form field %s: %w", field[0], err)
		}
	}

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(
		`form-data; name="file"; filename="%s"`,
		filepath.Base(filename),
	))
	h.Set("Content-Type", "application/zip")

	part, err := writer.CreatePart(h)
	if err != nil {
		return nil, fmt.Errorf("failed to create multipart form field: %w", err)
	}
	if _, err := part.Write(fileData); err != nil {
		return nil, fmt.Errorf("failed to write file bytes to form: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to close multipart writer: %w", err)
	}

	headers := map[string]string{
		"Content-Type": writer.FormDataContentType(),
		"Referer":      strings.TrimSuffix(s.client.baseURL, "/") + "/console/impex/import/upload",
	}
	resp, err := s.client.doRequest(ctx, http.MethodPost, "console/impex/import/upload", &body,
		headers)
	if err != nil {
		return nil, err
	}

	respBody, err := readAllBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upload failed: %s: %s", resp.Status, htmlTitle(respBody))
	}
	return parseImpexResult(respBody, impexImportResultIDs)
}
