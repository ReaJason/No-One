package builder

import (
	"strings"

	"noone/internal/comm/traffic"
)

func buildConnectionPatch(profile traffic.TrafficProfile) *ConnectionPatch {
	headers := make(map[string]string)
	query := make(map[string]string)
	cookies := make([]string, 0)
	for _, rule := range profile.Request.Match {
		if rule.Op != "exact" {
			continue
		}
		name := strings.TrimSpace(rule.Name)
		if name == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rule.Location)) {
		case "header":
			headers[name] = rule.Value
		case "query":
			query[name] = rule.Value
		case "cookie":
			cookies = append(cookies, name+"="+rule.Value)
		}
	}
	if len(cookies) > 0 {
		headers["Cookie"] = strings.Join(cookies, "; ")
	}
	if len(headers) == 0 && len(query) == 0 {
		return nil
	}
	return &ConnectionPatch{SuggestedHeaders: headers, SuggestedQueryParams: query}
}
