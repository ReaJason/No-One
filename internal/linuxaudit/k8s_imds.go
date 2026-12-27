package linuxaudit

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type rawK8sVersion struct {
	GitVersion string `json:"gitVersion,omitempty"`
}

type rawSelfSubjectRulesReview struct {
	Status struct {
		ResourceRules []struct {
			Verbs         []string `json:"verbs,omitempty"`
			APIGroups     []string `json:"apiGroups,omitempty"`
			Resources     []string `json:"resources,omitempty"`
			ResourceNames []string `json:"resourceNames,omitempty"`
		} `json:"resourceRules,omitempty"`
		NonResourceRules []struct {
			Verbs           []string `json:"verbs,omitempty"`
			NonResourceURLs []string `json:"nonResourceURLs,omitempty"`
		} `json:"nonResourceRules,omitempty"`
	} `json:"status"`
}

var highRiskK8sResources = map[string]string{
	"*":                        "Wildcard resource permission",
	"pods/exec":                "Allows executing commands inside pods",
	"pods/attach":              "Allows attaching to running pod containers",
	"pods/ephemeralcontainers": "Allows injecting ephemeral containers into pods",
	"secrets":                  "Allows reading/modifying Kubernetes Secrets",
	"nodes/proxy":              "Allows direct Kubelet API proxy access",
	"clusterroles":             "Allows inspecting or escalating cluster-wide RBAC roles",
	"clusterrolebindings":      "Allows binding cluster-admin or privileged roles",
	"roles":                    "Allows modifying namespace RBAC roles",
	"rolebindings":             "Allows granting RBAC roles within namespace",
	"serviceaccounts/token":    "Allows minting ServiceAccount tokens",
	"daemonsets":               "Allows deploying privileged workloads across all nodes",
	"deployments":              "Allows deploying workloads that may mount hostPath/SA tokens",
	"pods":                     "Allows creating/modifying pods",
}

var highRiskK8sVerbs = map[string]bool{
	"*":           true,
	"create":      true,
	"update":      true,
	"patch":       true,
	"impersonate": true,
	"escalate":    true,
	"bind":        true,
}

func evaluateK8sRuleRisk(rule *K8sResourceRule) {
	if rule == nil {
		return
	}
	hasWildcardVerb := slices.Contains(rule.Verbs, "*")
	hasHighVerb := hasWildcardVerb
	for _, v := range rule.Verbs {
		if highRiskK8sVerbs[strings.ToLower(v)] {
			hasHighVerb = true
			break
		}
	}
	for _, r := range rule.Resources {
		lr := strings.ToLower(r)
		if lr == "*" && hasWildcardVerb {
			rule.HighRisk = true
			rule.Reason = "Cluster/Namespace wildcard (* on *) permissions"
			return
		}
		if desc, ok := highRiskK8sResources[lr]; ok {
			if lr == "secrets" || lr == "nodes/proxy" || hasHighVerb || slices.Contains(rule.Verbs, "get") || slices.Contains(rule.Verbs, "list") {
				rule.HighRisk = true
				rule.Reason = desc
				return
			}
		}
	}
	for _, v := range rule.Verbs {
		lv := strings.ToLower(v)
		if lv == "impersonate" || lv == "escalate" || lv == "bind" {
			rule.HighRisk = true
			rule.Reason = "RBAC privilege escalation verb: " + lv
			return
		}
	}
}

func AnalyzeK8sRBAC(raw *RawK8sRBACPayload) (*K8sRBACAnalysis, []Finding) {
	if raw == nil {
		return nil, nil
	}
	res := &K8sRBACAnalysis{
		Detected:               raw.Detected,
		APIHost:                raw.APIHost,
		APIPort:                raw.APIPort,
		Namespace:              raw.Namespace,
		Token:                  raw.Token, // Full-Visibility: keep plaintext SA token verbatim
		CACrt:                  raw.CACrt, // Full-Visibility: keep plaintext CA cert verbatim
		APIReachable:           raw.APIReachable,
		AccessChecks:           raw.AccessChecks,
		SelfSubjectRulesReview: raw.SelfSubjectRulesReview,
		Error:                  raw.Error,
	}

	var findings []Finding
	if !raw.Detected && raw.Token == "" && raw.APIHost == "" {
		return res, findings
	}

	if raw.VersionJSON != "" {
		var ver rawK8sVersion
		if err := json.Unmarshal([]byte(raw.VersionJSON), &ver); err == nil {
			res.ClusterVersion = ver.GitVersion
		}
	}

	if raw.Token != "" {
		findings = append(findings, Finding{
			ID:          "k8s.service_account_token",
			Category:    ActionK8sRBAC,
			Severity:    RiskMedium,
			Title:       "Kubernetes ServiceAccount token present",
			Description: fmt.Sprintf("ServiceAccount token discovered for namespace %q (API %s:%s).", firstNonEmpty(raw.Namespace, "default"), raw.APIHost, raw.APIPort),
			Evidence:    raw.Token,
			Vector:      "k8s_service_account",
			Target:      raw.Namespace,
		})
	}

	if raw.SelfSubjectRulesReview != "" {
		var review rawSelfSubjectRulesReview
		if err := json.Unmarshal([]byte(raw.SelfSubjectRulesReview), &review); err == nil {
			for _, rr := range review.Status.ResourceRules {
				rule := K8sResourceRule{
					Verbs:         rr.Verbs,
					APIGroups:     rr.APIGroups,
					Resources:     rr.Resources,
					ResourceNames: rr.ResourceNames,
				}
				evaluateK8sRuleRisk(&rule)
				res.Rules = append(res.Rules, rule)
				if rule.HighRisk {
					sev := RiskHigh
					if slices.Contains(rule.Verbs, "*") && slices.Contains(rule.Resources, "*") {
						sev = RiskCritical
					} else if slices.Contains(rule.Resources, "pods/exec") || slices.Contains(rule.Resources, "secrets") || slices.Contains(rule.Resources, "clusterrolebindings") {
						sev = RiskCritical
					}
					findings = append(findings, Finding{
						ID:          "k8s.rbac.high_risk_rule",
						Category:    ActionK8sRBAC,
						Severity:    sev,
						Title:       "High-risk Kubernetes RBAC rule: " + rule.Reason,
						Description: fmt.Sprintf("verbs=%v resources=%v apiGroups=%v", rule.Verbs, rule.Resources, rule.APIGroups),
						Evidence:    fmt.Sprintf("verbs=%v resources=%v", rule.Verbs, rule.Resources),
						Vector:      "k8s_rbac",
						Target:      raw.Namespace,
					})
				}
			}
			for _, nrr := range review.Status.NonResourceRules {
				res.Rules = append(res.Rules, K8sResourceRule{
					Verbs:           nrr.Verbs,
					NonResourceURLs: nrr.NonResourceURLs,
				})
			}
		}
	}

	for _, chk := range raw.AccessChecks {
		if !chk.Allowed {
			continue
		}
		targetRes := chk.Resource
		if chk.Subresource != "" {
			targetRes += "/" + chk.Subresource
		}
		if _, high := highRiskK8sResources[strings.ToLower(targetRes)]; high || highRiskK8sVerbs[strings.ToLower(chk.Verb)] {
			res.HighRiskAllowed = append(res.HighRiskAllowed, chk)
			sev := RiskHigh
			if targetRes == "pods/exec" || targetRes == "secrets" || targetRes == "clusterroles" || targetRes == "clusterrolebindings" || targetRes == "nodes/proxy" {
				sev = RiskCritical
			}
			findings = append(findings, Finding{
				ID:          "k8s.access." + strings.ReplaceAll(targetRes, "/", "_") + "." + chk.Verb,
				Category:    ActionK8sRBAC,
				Severity:    sev,
				Title:       fmt.Sprintf("K8s RBAC allows %s on %s", chk.Verb, targetRes),
				Description: fmt.Sprintf("SelfSubjectAccessReview confirmed %s %s in namespace %q is allowed.", chk.Verb, targetRes, firstNonEmpty(chk.Namespace, raw.Namespace)),
				Evidence:    chk.Reason,
				Vector:      "k8s_rbac:" + targetRes,
				Target:      targetRes,
			})
		}
	}

	return res, findings
}

func AnalyzeCloudIMDS(rawJSON json.RawMessage) ([]IMDSAnalysis, []Finding) {
	trimmed := strings.TrimSpace(string(rawJSON))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}

	var rawItems []RawCloudIMDSPayload
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(rawJSON, &rawItems); err != nil {
			return nil, nil
		}
	} else {
		var single RawCloudIMDSPayload
		if err := json.Unmarshal(rawJSON, &single); err != nil {
			return nil, nil
		}
		rawItems = []RawCloudIMDSPayload{single}
	}

	var out []IMDSAnalysis
	var findings []Finding
	for _, item := range rawItems {
		prov := strings.ToLower(strings.TrimSpace(item.Provider))
		if prov == "" {
			prov = "none"
		}
		reachable := item.Reachable || (prov != "none" && (item.InstanceID != "" || item.IAMRole != "" || item.CredentialsJSON != "" || item.IMDSv2Token != "" || item.UserData != "" || len(item.MetadataRaw) > 0))
		entry := IMDSAnalysis{
			Probed:          item.Probed,
			Provider:        prov,
			Version:         item.Version,
			Reachable:       reachable,
			IMDSv2Token:     item.IMDSv2Token, // Full-Visibility: verbatim plaintext
			InstanceID:      item.InstanceID,
			IAMRole:         item.IAMRole,
			AccessKeyID:     item.AccessKeyID,     // Full-Visibility: verbatim plaintext
			SecretAccessKey: item.SecretAccessKey, // Full-Visibility: verbatim plaintext
			SessionToken:    item.SessionToken,    // Full-Visibility: verbatim plaintext
			Expiration:      item.Expiration,
			CredentialsJSON: item.CredentialsJSON, // Full-Visibility: verbatim plaintext
			UserData:        item.UserData,        // Full-Visibility: verbatim plaintext
			MetadataRaw:     item.MetadataRaw,     // Full-Visibility: verbatim plaintext
			Error:           item.Error,
		}
		extractCredentialsFields(&entry)
		out = append(out, entry)

		if !entry.Reachable || prov == "none" {
			continue
		}
		hasCreds := entry.CredentialsJSON != "" || entry.AccessKeyID != "" || entry.SecretAccessKey != "" || entry.SessionToken != ""
		if hasCreds {
			findings = append(findings, Finding{
				ID:          "imds.credentials." + prov,
				Category:    ActionCloudIMDS,
				Severity:    RiskCritical,
				Title:       fmt.Sprintf("Cloud IMDS temporary IAM credentials retrieved (%s)", strings.ToUpper(prov)),
				Description: fmt.Sprintf("Metadata endpoint for %s exposed IAM role %q credentials.", prov, entry.IAMRole),
				Evidence:    firstNonEmpty(entry.CredentialsJSON, entry.AccessKeyID),
				Vector:      "cloud_imds_credentials:" + prov,
				Target:      entry.IAMRole,
			})
		} else {
			findings = append(findings, Finding{
				ID:          "imds.reachable." + prov,
				Category:    ActionCloudIMDS,
				Severity:    RiskMedium,
				Title:       fmt.Sprintf("Cloud IMDS metadata reachable (%s)", strings.ToUpper(prov)),
				Description: fmt.Sprintf("Instance metadata service for %s responded (instance_id=%q).", prov, entry.InstanceID),
				Evidence:    firstNonEmpty(entry.InstanceID, entry.IMDSv2Token),
				Vector:      "cloud_imds:" + prov,
				Target:      entry.InstanceID,
			})
		}
		if entry.UserData != "" {
			findings = append(findings, Finding{
				ID:          "imds.user_data." + prov,
				Category:    ActionCloudIMDS,
				Severity:    RiskHigh,
				Title:       fmt.Sprintf("Cloud IMDS user-data exposed (%s)", strings.ToUpper(prov)),
				Description: "Instance user-data script/payload may contain bootstrap secrets or join tokens.",
				Evidence:    entry.UserData,
				Vector:      "cloud_imds_userdata:" + prov,
			})
		}
	}
	return out, findings
}

func extractCredentialsFields(entry *IMDSAnalysis) {
	if entry == nil || strings.TrimSpace(entry.CredentialsJSON) == "" {
		return
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(entry.CredentialsJSON), &m); err != nil {
		return
	}
	pickStr := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return v
			}
		}
		return ""
	}
	if entry.AccessKeyID == "" {
		entry.AccessKeyID = pickStr("AccessKeyId", "accessKeyId", "access_key_id", "TmpSecretId")
	}
	if entry.SecretAccessKey == "" {
		entry.SecretAccessKey = pickStr("SecretAccessKey", "secretAccessKey", "secret_access_key", "TmpSecretKey")
	}
	if entry.SessionToken == "" {
		entry.SessionToken = pickStr("Token", "SecurityToken", "SessionToken", "sessionToken", "access_token")
	}
	if entry.Expiration == "" {
		entry.Expiration = pickStr("Expiration", "expiration", "expires_in")
	}
}
