// Mutating HTTP is separate from the 2.1 GET host list. A grant names an
// exact method and HTTPS resource. No host wildcards, URL templates, query
// parameters, arbitrary headers, cookies, host credentials or arbitrary content types.
package wasmplugin

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const MaxHTTPWriteBody = 2048

type HTTPWriteRule struct {
	URL     string   `json:"url"`
	Methods []string `json:"methods"`
}

func writeVersion(v string) bool { return v == "2.2.0" || v == "^2.2.0" || secretVersion(v) }
func writeVerb(method string) bool {
	switch method {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

var apiPath = regexp.MustCompile(`^/([a-zA-Z0-9._~-]+(/[a-zA-Z0-9._~-]+)*)?$`)

func writeURL(s string) bool {
	if len(s) > 1024 || !strings.HasPrefix(s, "https://") {
		return false
	}
	u, err := url.ParseRequestURI(s)
	if err != nil || u.User != nil || u.Scheme != "https" || !exactPublicHost(u.Host) || u.String() != s || u.RawQuery != "" || u.ForceQuery || u.RawPath != "" || !apiPath.MatchString(u.Path) {
		return false
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func parseWrites(v any) ([]HTTPWriteRule, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 || len(arr) > 8 {
		return nil, false
	}
	rules := make([]HTTPWriteRule, 0, len(arr))
	seen := map[string]bool{}
	for _, item := range arr {
		m, _ := item.(map[string]any)
		if !only(m, "url", "methods") {
			return nil, false
		}
		resource, _ := m["url"].(string)
		methods, _ := m["methods"].([]any)
		if !writeURL(resource) || seen[resource] || len(methods) == 0 || len(methods) > 4 {
			return nil, false
		}
		seen[resource] = true
		rule := HTTPWriteRule{URL: resource}
		for _, x := range methods {
			verb, _ := x.(string)
			if !writeVerb(verb) || slices.Contains(rule.Methods, verb) {
				return nil, false
			}
			rule.Methods = append(rule.Methods, verb)
		}
		rules = append(rules, rule)
	}
	return rules, true
}

func (p Permissions) writeParams(verb string, m map[string]any) (string, []byte, bool) {
	s, _ := m["url"].(string)
	if !writeVerb(verb) || !writeURL(s) {
		return "", nil, false
	}
	permitted := slices.ContainsFunc(p.HTTPWrite, func(r HTTPWriteRule) bool { return r.URL == s && slices.Contains(r.Methods, verb) })
	if !permitted {
		return "", nil, false
	}
	if verb == "DELETE" {
		return s, nil, only(m, "url")
	}
	data, ok := m["body"].(map[string]any)
	if !ok || !only(m, "url", "body") {
		return "", nil, false
	}
	b, err := json.Marshal(data)
	if err != nil || len(b) > MaxHTTPWriteBody {
		return "", nil, false
	}
	return s, b, true
}

// ValidateHTTPWrite is also used at the transport boundary; the source of
// permissions is the authenticated, digest-bound execution, never guest JSON.
func (p Permissions) ValidateHTTPWrite(verb string, raw []byte) (string, []byte, bool) {
	v, ok := readJSON(raw, maxHostRequest)
	if !ok {
		return "", nil, false
	}
	m, _ := v.(map[string]any)
	return p.writeParams(verb, m)
}
