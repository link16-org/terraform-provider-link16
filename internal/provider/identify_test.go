package provider

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	testKey    = "l16sk_test_secret"
	testSource = "11111111-2222-4333-8444-555555555555"
	testPrefix = "/api/v1/identify/organizations/org/projects/project/names"
)

type sequence int

const (
	fixedSequence sequence = iota
	scopedSequence
	sharedSequence
)

type identifyTemplate struct {
	family    string
	alias     string
	version   int64
	parameter string
	sequence  sequence
	counter   int
}

type identifyName struct {
	ID, Name, Origin string
	Template         *identifyTemplate
	Version          int64
	ResourceID       *string
	Parameters       map[string]string
	Valid, Deleted   bool
}

type fault struct {
	before func()
	lose   bool
	status int
	code   string
}

type identify struct {
	*httptest.Server
	mu          sync.Mutex
	templates   []*identifyTemplate
	assignments map[string][]string
	names       []*identifyName
	replies     map[string]int
	bodies      map[string]map[string]any
	calls       map[string]int
	faults      map[string][]fault
	rejected    func(string) bool
}

func newIdentify(t *testing.T) *identify {
	t.Helper()
	t.Setenv("L16_SERVER", "")
	t.Setenv("L16_API_KEY", "")
	fake := &identify{
		templates: []*identifyTemplate{
			{family: "family-scoped", alias: "scoped", version: 1, parameter: "app", sequence: scopedSequence},
			{family: "family-shared", alias: "shared", version: 1, parameter: "app", sequence: sharedSequence},
			{family: "family-fixed", alias: "fixed", version: 1, parameter: "app"},
		},
		assignments: map[string][]string{
			"azurerm_storage_account": {"scoped"},
			"aws_s3_bucket":           {"fixed"},
			"kubernetes_namespace_v1": {"shared"},
			"aws_iam_role":            {"scoped", "fixed"},
		},
		replies:  map[string]int{},
		bodies:   map[string]map[string]any{},
		calls:    map[string]int{},
		faults:   map[string][]fault{},
		rejected: func(string) bool { return false },
	}
	fake.Server = httptest.NewServer(fake)
	t.Cleanup(fake.Close)
	return fake
}

func (f *identify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testKey {
		refuse(w, http.StatusUnauthorized, "AUTHENTICATION_REQUIRED", nil)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, testPrefix)
	if !ok {
		refuse(w, http.StatusNotFound, "NOT_FOUND", nil)
		return
	}
	var body map[string]any
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest, "INVALID_INPUT", nil)
			return
		}
	}
	operation := "list"
	switch {
	case rest == "/check":
		operation = "check"
	case strings.HasSuffix(rest, "/delete"):
		operation = "delete"
	case rest != "":
		operation = "read"
	case r.Method == http.MethodPost:
		operation = body["mode"].(string)
	}

	f.mu.Lock()
	f.calls[operation]++
	var planned fault
	if queue := f.faults[operation]; len(queue) > 0 {
		planned, f.faults[operation] = queue[0], queue[1:]
	}
	f.mu.Unlock()
	if planned.before != nil {
		planned.before()
	}
	if planned.status != 0 {
		refuse(w, planned.status, planned.code, nil)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	target := w
	if planned.lose {
		target = httptest.NewRecorder()
	}
	switch operation {
	case "check":
		f.check(target, body["candidates"].([]any)[0].(map[string]any))
	case "delete":
		f.delete(target, strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/delete"))
	case "read":
		f.read(target, strings.TrimPrefix(rest, "/"), r.URL.Query().Get("details") == "true")
	case "list":
		f.list(target, r)
	default:
		f.generate(target, operation, body)
	}
	if planned.lose {
		connection, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			connection.Close()
		}
	}
}

func (f *identify) generate(w http.ResponseWriter, mode string, body map[string]any) {
	requestID, _ := body["requestId"].(string)
	if mode == "persist" {
		if previous, seen := f.bodies[requestID]; seen {
			if !reflect.DeepEqual(previous, body) {
				refuse(w, http.StatusConflict, "REQUEST_ID_CONFLICT", nil)
				return
			}
			stored := f.names[f.replies[requestID]]
			answer(w, generated(mode, stored.Template, stored.Version, &stored.ID, stored.Name, true, false, nil))
			return
		}
		if body["createOnly"] != true || body["version"] == nil || body["versionHistoryId"] == nil {
			refuse(w, http.StatusBadRequest, "INVALID_INPUT", nil)
			return
		}
	}
	template, code := f.selectTemplate(body)
	if code != "" {
		refuse(w, map[string]int{"NOT_FOUND": 404, "PREREQUISITE_FAILED": 409}[code], code,
			map[string]any{"reason": "SOURCE_TEMPLATE_AMBIGUOUS", "templateAliases": []string{"scoped", "fixed"}})
		return
	}
	parameters := map[string]string{}
	for key, value := range body["parameters"].(map[string]any) {
		parameters[key] = value.(string)
	}
	if value := parameters[template.parameter]; value == "" || len(parameters) != 1 {
		refuse(w, http.StatusBadRequest, "INVALID_INPUT", map[string]any{"fields": []map[string]any{{
			"path": []string{"parameters", template.parameter}, "message": "The template version needs a value for this parameter",
		}}})
		return
	}
	if mode == "candidate" {
		if body["resourceId"] != nil || body["createOnly"] != nil {
			refuse(w, http.StatusBadRequest, "INVALID_INPUT", nil)
			return
		}
		answer(w, generated(mode, template, template.version, nil, "", false, false, nil))
		return
	}

	var resourceID *string
	if value, ok := body["resourceId"].(string); ok {
		resourceID = &value
		for _, stored := range f.names {
			if stored.ResourceID != nil && *stored.ResourceID == value && !stored.Deleted && stored.Valid {
				if mode == "preview" {
					answer(w, generated(mode, stored.Template, stored.Version, &stored.ID, stored.Name, true, false, nil))
				} else {
					refuse(w, http.StatusConflict, "PREREQUISITE_FAILED", map[string]any{"reason": "RESOURCE_NAME_EXISTS", "existingNameId": stored.ID})
				}
				return
			}
		}
	}

	name, valid := "", false
	counter := template.counter
	for attempt := 0; attempt < 3 && !valid; attempt++ {
		name = template.alias + "-" + parameters[template.parameter]
		switch template.sequence {
		case scopedSequence:
			name = scopedCandidate(parameters[template.parameter], body["resourceId"], attempt)
		case sharedSequence:
			counter++
			name += fmt.Sprintf("-%03d", counter)
		}
		valid = !f.rejected(name) && !f.taken(name)
	}
	if expected, ok := body["expectedName"].(string); ok && (!valid || expected != name) {
		refuse(w, http.StatusConflict, "STALE_REVISION", nil)
		return
	}
	eligible := valid && (template.sequence == fixedSequence || template.sequence == scopedSequence && resourceID != nil)
	if mode == "preview" || !valid {
		var failures []string
		if !valid {
			failures = []string{"RULE_FAILED"}
		}
		if mode == "persist" {
			template.counter = counter
		}
		answer(w, generated(mode, template, template.version, nil, name, valid, eligible && mode == "preview", failures))
		return
	}
	template.counter = counter
	stored := f.store(identifyName{
		Name: name, Origin: "GENERATED", Template: template, Version: template.version,
		ResourceID: resourceID, Parameters: parameters, Valid: true,
	})
	f.bodies[requestID], f.replies[requestID] = body, len(f.names)-1
	answer(w, generated(mode, template, template.version, &stored.ID, name, true, false, nil))
}

func scopedCandidate(app string, resourceID any, attempt int) string {
	return fmt.Sprintf("scoped-%s-%04x%d", app, crc32.ChecksumIEEE(fmt.Append(nil, resourceID))&0xffff, attempt)
}

func (f *identify) selectTemplate(selector map[string]any) (*identifyTemplate, string) {
	var aliases []string
	for _, template := range f.templates {
		if template.family == selector["versionHistoryId"] && float64(template.version) == selector["version"] {
			aliases = append(aliases, template.alias)
		}
	}
	if alias, ok := selector["alias"].(string); ok {
		aliases = []string{alias}
	}
	if resourceType, ok := selector["resourceType"].(string); ok && selector["sourceId"] == testSource {
		aliases = f.assignments[resourceType]
	}
	if len(aliases) > 1 {
		return nil, "PREREQUISITE_FAILED"
	}
	for _, template := range f.templates {
		if len(aliases) == 1 && template.alias == aliases[0] {
			return template, ""
		}
	}
	return nil, "NOT_FOUND"
}

func (f *identify) check(w http.ResponseWriter, candidate map[string]any) {
	name := candidate["name"].(string)
	template, code := f.selectTemplate(candidate)
	result := map[string]any{"name": name, "status": "UNMATCHED", "availability": nil, "reason": "NO_MATCHING_TEMPLATE", "template": nil}
	if candidate["alias"] != nil && code != "" {
		refuse(w, http.StatusNotFound, code, nil)
		return
	}
	if template != nil {
		result["template"] = map[string]any{
			"id": template.family + "-version", "versionHistoryId": template.family, "version": template.version,
			"name": "Names", "alias": template.alias, "uniquenessScope": "ORGANIZATION",
		}
		result["status"], result["reason"], result["availability"] = "COMPLIANT", "STANDARD_MET", "AVAILABLE"
		if f.taken(name) {
			result["reason"], result["availability"] = "NAME_TAKEN", "TAKEN"
		}
		if !strings.HasPrefix(name, template.alias+"-") {
			result["status"], result["reason"] = "NONCOMPLIANT", "RULE_FAILED"
		}
	}
	answer(w, map[string]any{"results": []any{result}})
}

func (f *identify) list(w http.ResponseWriter, r *http.Request) {
	var matches []*identifyName
	for _, stored := range f.names {
		if stored.Name == r.URL.Query().Get("name") && !stored.Deleted {
			matches = append(matches, stored)
		}
	}
	index := 0
	fmt.Sscan(r.URL.Query().Get("cursor"), &index)
	results, next := []any{}, any(nil)
	if index < len(matches) {
		results = append(results, matches[index].summary())
	}
	if index+1 < len(matches) {
		next = fmt.Sprint(index + 1)
	}
	answer(w, map[string]any{"results": results, "totalResults": nil, "nextCursor": next})
}

func (f *identify) read(w http.ResponseWriter, id string, details bool) {
	stored := f.byID(id)
	switch {
	case stored == nil || stored.Deleted && !details:
		refuse(w, http.StatusNotFound, "NOT_FOUND", nil)
	case stored.Deleted:
		answer(w, map[string]any{"deleted": true})
	default:
		view := stored.summary()
		if details {
			view["versionHistoryId"] = stored.Template.family
			view["resourceId"] = stored.ResourceID
			view["parameters"] = stored.Parameters
		}
		answer(w, view)
	}
}

func (f *identify) delete(w http.ResponseWriter, id string) {
	stored := f.byID(id)
	if stored == nil || stored.Deleted {
		refuse(w, http.StatusNotFound, "NOT_FOUND", nil)
		return
	}
	stored.Deleted = true
	answer(w, map[string]any{"id": id, "name": stored.Name, "origin": stored.Origin, "deletedAt": "2026-01-01T00:00:00Z"})
}

func (f *identify) store(name identifyName) *identifyName {
	name.ID = fmt.Sprintf("name-%d", len(f.names)+1)
	f.names = append(f.names, &name)
	return &name
}

func (f *identify) add(alias string, name identifyName) *identifyName {
	f.mu.Lock()
	defer f.mu.Unlock()
	template, _ := f.selectTemplate(map[string]any{"alias": alias})
	name.Template, name.Version = template, template.version
	return f.store(name)
}

func (f *identify) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, template := range f.templates {
		template.version++
	}
}

func (f *identify) inject(operation string, faults ...fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults[operation] = append(f.faults[operation], faults...)
}

func (f *identify) live() []identifyName {
	f.mu.Lock()
	defer f.mu.Unlock()
	var live []identifyName
	for _, stored := range f.names {
		if !stored.Deleted {
			live = append(live, *stored)
		}
	}
	return live
}

func (f *identify) called(operation string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[operation]
}

func (f *identify) taken(name string) bool {
	return slices.ContainsFunc(f.names, func(stored *identifyName) bool { return stored.Name == name && !stored.Deleted })
}

func (f *identify) byID(id string) *identifyName {
	for _, stored := range f.names {
		if stored.ID == id {
			return stored
		}
	}
	return nil
}

func (n *identifyName) summary() map[string]any {
	return map[string]any{
		"id": n.ID, "name": n.Name, "isValid": n.Valid, "origin": n.Origin, "createdAt": "2026-01-01T00:00:00Z",
		"template": map[string]any{"name": "Names", "alias": n.Template.alias, "version": n.Version},
	}
}

func generated(mode string, template *identifyTemplate, version int64, id *string, name string, valid, eligible bool, failures []string) map[string]any {
	result := map[string]any{
		"mode":             mode,
		"template":         map[string]any{"versionHistoryId": template.family, "version": version, "alias": template.alias, "name": "Names"},
		"generatedName":    nil,
		"validationErrors": []any{},
	}
	if name != "" {
		view := map[string]any{"id": id, "name": name, "isValid": valid}
		if mode == "preview" {
			view["planEligible"] = eligible
		}
		result["generatedName"] = view
	}
	for _, code := range failures {
		result["validationErrors"] = append(result["validationErrors"].([]any), map[string]any{"code": code, "message": "Generated name failed validation"})
	}
	return result
}

func answer(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, code string, extra map[string]any) {
	data := map[string]any{"code": code}
	maps.Copy(data, extra)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": true, "statusCode": status, "message": "upstream text", "data": data})
}
