package hooks

import "noone/internal/comm/traffic"

type BuildResult struct {
	Runtime         string
	Profile         string
	Filename        string
	ContentType     string
	Content         string
	DeployGuide     string
	RollbackGuide   string
	SHA256          string
	TrafficProfile  *traffic.TrafficProfile
	ConnectionPatch *ConnectionPatch
}

type ConnectionPatch struct {
	SuggestedHeaders     map[string]string
	SuggestedQueryParams map[string]string
}
