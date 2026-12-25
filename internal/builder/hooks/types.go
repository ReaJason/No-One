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
	Artifacts       []Artifact
	TrafficProfile  *traffic.TrafficProfile
	ConnectionPatch *ConnectionPatch
}

type Artifact struct {
	Filename    string
	ContentType string
	Encoding    string
	Content     string
	SHA256      string
}

type ConnectionPatch struct {
	SuggestedHeaders     map[string]string
	SuggestedQueryParams map[string]string
}
