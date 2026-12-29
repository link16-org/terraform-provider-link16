package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	requestAttempts  = 4
	requestTimeout   = time.Minute
	maxResponseBytes = 4 << 20
)

type client struct {
	http       *http.Client
	origin     string
	apiKey     string
	userAgent  string
	retryDelay time.Duration
}

func newClient(origin, apiKey, version string) *client {
	return &client{
		http: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		origin:     origin,
		apiKey:     apiKey,
		userAgent:  "terraform-provider-link16/" + version,
		retryDelay: time.Second,
	}
}

type scope struct {
	organizationID string
	projectID      string
}

type templateSelector struct {
	Alias        string `json:"alias,omitempty"`
	SourceID     string `json:"sourceId,omitempty"`
	ResourceType string `json:"resourceType,omitempty"`
}

type generateRequest struct {
	Mode string `json:"mode"`
	templateSelector
	VersionHistoryID string            `json:"versionHistoryId,omitempty"`
	Version          int64             `json:"version,omitempty"`
	Parameters       map[string]string `json:"parameters"`
	ResourceID       string            `json:"resourceId,omitempty"`
	RequestID        string            `json:"requestId,omitempty"`
	CreateOnly       bool              `json:"createOnly,omitempty"`
	ExpectedName     string            `json:"expectedName,omitempty"`
}

type generateResponse struct {
	Template struct {
		VersionHistoryID string `json:"versionHistoryId"`
		Version          int64  `json:"version"`
	} `json:"template"`
	GeneratedName *struct {
		ID           *string `json:"id"`
		Name         string  `json:"name"`
		IsValid      bool    `json:"isValid"`
		PlanEligible bool    `json:"planEligible"`
	} `json:"generatedName"`
	ValidationErrors []struct {
		Code string `json:"code"`
	} `json:"validationErrors"`
}

type storedName struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsValid  bool   `json:"isValid"`
	Origin   string `json:"origin"`
	Template *struct {
		Version int64 `json:"version"`
	} `json:"template"`

	Deleted          bool              `json:"deleted"`
	VersionHistoryID *string           `json:"versionHistoryId"`
	ResourceID       *string           `json:"resourceId"`
	Parameters       map[string]string `json:"parameters"`
}

type nameCandidate struct {
	Name string `json:"name"`
	templateSelector
}

type nameCheck struct {
	Status       string  `json:"status"`
	Availability *string `json:"availability"`
	Reason       string  `json:"reason"`
	Template     *struct {
		ID               string `json:"id"`
		VersionHistoryID string `json:"versionHistoryId"`
		Version          int64  `json:"version"`
		Name             string `json:"name"`
		Alias            string `json:"alias"`
		UniquenessScope  string `json:"uniquenessScope"`
	} `json:"template"`
}

func (c *client) generate(ctx context.Context, s scope, request generateRequest) (generateResponse, *apiError) {
	response, err := call[generateResponse](ctx, c, http.MethodPost, s.path(), request)
	if err == nil && (response.Template.VersionHistoryID == "" || response.Template.Version < 1) {
		return response, &apiError{detail: "The response names no template version.", outcomeUnknown: request.Mode == "persist"}
	}
	return response, err
}

func (c *client) readName(ctx context.Context, s scope, id string) (storedName, *apiError) {
	stored, err := call[storedName](ctx, c, http.MethodGet, s.path(id)+"?details=true", nil)
	if err == nil && !stored.Deleted && (stored.ID != id || stored.Name == "") {
		return stored, &apiError{detail: "The response does not describe the requested name."}
	}
	return stored, err
}

func (c *client) findNames(ctx context.Context, s scope, name string) ([]storedName, *apiError) {
	var found []storedName
	query := url.Values{"name": {name}, "limit": {"100"}}
	for {
		page, err := call[struct {
			Results    []storedName `json:"results"`
			NextCursor *string      `json:"nextCursor"`
		}](ctx, c, http.MethodGet, s.path()+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		for _, stored := range page.Results {
			if stored.Name == name {
				found = append(found, stored)
			}
		}
		if page.NextCursor == nil {
			return found, nil
		}
		if *page.NextCursor == query.Get("cursor") {
			return nil, &apiError{detail: "The list of names repeats a page."}
		}
		query.Set("cursor", *page.NextCursor)
	}
}

func (c *client) checkName(ctx context.Context, s scope, candidate nameCandidate) (nameCheck, *apiError) {
	response, err := call[struct {
		Results []nameCheck `json:"results"`
	}](ctx, c, http.MethodPost, s.path("check"), map[string][]nameCandidate{"candidates": {candidate}})
	if err != nil {
		return nameCheck{}, err
	}
	if len(response.Results) != 1 || response.Results[0].Status == "" {
		return nameCheck{}, &apiError{detail: "The response holds no result for the name."}
	}
	return response.Results[0], nil
}

func (c *client) deleteName(ctx context.Context, s scope, id string) *apiError {
	_, err := call[struct{}](ctx, c, http.MethodPost, s.path(id, "delete"), struct{}{})
	if err == nil || err.code != "NOT_FOUND" {
		return err
	}
	if stored, readErr := c.readName(ctx, s, id); readErr == nil && stored.Deleted {
		return nil
	}
	return err
}

func (s scope) path(segments ...string) string {
	path := "/api/v1/identify/organizations/" + url.PathEscape(s.organizationID) +
		"/projects/" + url.PathEscape(s.projectID) + "/names"
	for _, segment := range segments {
		path += "/" + url.PathEscape(segment)
	}
	return path
}

func call[T any](ctx context.Context, c *client, method, path string, body any) (T, *apiError) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			var none T
			return none, &apiError{detail: "The request could not be encoded."}
		}
	}
	outcomeUnknown := false
	for attempt := 0; ; attempt++ {
		result, err := send[T](ctx, c, method, path, payload)
		if err == nil {
			return result, nil
		}
		outcomeUnknown = err.outcomeUnknown || outcomeUnknown && !err.settlesOutcome()
		err.outcomeUnknown = outcomeUnknown
		if !err.retryable || attempt == requestAttempts-1 {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, err
		case <-time.After(c.retryDelay << attempt):
		}
	}
}

func send[T any](ctx context.Context, c *client, method, path string, payload []byte) (T, *apiError) {
	var result T
	request, err := http.NewRequestWithContext(ctx, method, c.origin+path, bytes.NewReader(payload))
	if err != nil {
		return result, &apiError{detail: "The request could not be built."}
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.userAgent)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return result, transportError(ctx, err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return result, transportError(ctx, err)
	}
	if response.StatusCode != http.StatusOK {
		return result, responseError(response.StatusCode, content)
	}
	if err := json.Unmarshal(content, &result); err != nil {
		return result, &apiError{detail: "The server sent an unreadable response.", retryable: true, outcomeUnknown: true}
	}
	return result, nil
}

type apiError struct {
	code            string
	detail          string
	fields          []fieldError
	existingNameID  string
	templateAliases []string
	retryable       bool
	outcomeUnknown  bool
}

type fieldError struct {
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

var errorDetails = map[string]string{
	"INVALID_INPUT":           "The API rejected the input.",
	"AUTHENTICATION_REQUIRED": "The API did not accept the API key.",
	"INSUFFICIENT_SCOPE":      "The credential lacks a scope this operation needs.",
	"ACCESS_DENIED":           "The API key may read the target but lacks the permission for this operation.",
	"NOT_FOUND":               "The Project, template, source or name does not exist, or the API key has no access to it.",
	"STALE_REVISION":          "The target changed since it was read.",
	"PREREQUISITE_FAILED":     "The state of the target does not allow this operation.",
	"REQUEST_ID_CONFLICT":     "The request ID was used for another request.",
	"MISDIRECTED_REQUEST":     "The server does not serve this origin. Check the server setting.",
	"INTERNAL_ERROR":          "The API failed unexpectedly.",
	"UNAVAILABLE":             "The service is unavailable and nothing took effect.",
	"OUTCOME_UNKNOWN":         "The service failed and the outcome is unknown.",
	"NOT_CONFIGURED":          "The server does not offer this operation to the credential.",
}

func responseError(status int, content []byte) *apiError {
	var body struct {
		Data struct {
			Code            string       `json:"code"`
			Reason          string       `json:"reason"`
			TemplateAliases []string     `json:"templateAliases"`
			Fields          []fieldError `json:"fields"`
			ExistingNameID  string       `json:"existingNameId"`
		} `json:"data"`
	}
	transient := status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout
	detail, known := "", false
	if json.Unmarshal(content, &body) == nil {
		detail, known = errorDetails[body.Data.Code]
	}
	if !known {
		return &apiError{
			detail:         fmt.Sprintf("The server answered with an unexpected HTTP status %d.", status),
			retryable:      transient,
			outcomeUnknown: transient && status != http.StatusTooManyRequests,
		}
	}
	failure := &apiError{
		code:           body.Data.Code,
		detail:         detail,
		retryable:      slices.Contains([]string{"UNAVAILABLE", "OUTCOME_UNKNOWN", "INTERNAL_ERROR"}, body.Data.Code),
		outcomeUnknown: slices.Contains([]string{"OUTCOME_UNKNOWN", "INTERNAL_ERROR"}, body.Data.Code),
	}
	if failure.code == "INVALID_INPUT" {
		failure.fields = body.Data.Fields
	}
	if failure.code == "PREREQUISITE_FAILED" && identifierPattern.MatchString(body.Data.ExistingNameID) {
		failure.existingNameID = body.Data.ExistingNameID
	}
	if failure.code == "PREREQUISITE_FAILED" && body.Data.Reason == "SOURCE_TEMPLATE_AMBIGUOUS" {
		failure.detail = "Several usable active templates are assigned to the resource type."
		failure.templateAliases = body.Data.TemplateAliases
	}
	return failure
}

func transportError(ctx context.Context, err error) *apiError {
	if ctx.Err() != nil {
		return &apiError{detail: "The request was canceled.", outcomeUnknown: true}
	}
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return &apiError{detail: "The TLS certificate of the server could not be verified: " + certificate.Err.Error()}
	}
	var operation *net.OpError
	if errors.As(err, &operation) && operation.Op == "dial" {
		return &apiError{detail: "The server could not be reached: " + operation.Error(), retryable: true}
	}
	return &apiError{detail: "The connection failed before the server answered.", retryable: true, outcomeUnknown: true}
}

func (e *apiError) settlesOutcome() bool {
	return slices.Contains([]string{"INVALID_INPUT", "PREREQUISITE_FAILED", "STALE_REVISION"}, e.code)
}

func (e *apiError) Error() string {
	text := e.detail
	if e.code != "" {
		text += " (" + e.code + ")"
	}
	for _, field := range e.fields {
		path := make([]string, len(field.Path))
		for i, segment := range field.Path {
			path[i] = fmt.Sprint(segment)
		}
		text += "\n" + printable(strings.Join(path, ".")) + ": " + printable(field.Message)
	}
	return text
}

func printable(text string) string {
	runes := []rune(text)
	if len(runes) > 300 {
		runes = runes[:300]
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, string(runes))
}
