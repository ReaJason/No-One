package java

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/store"
)

const (
	maxAutoStubRounds  = 3
	maxAutoStubClasses = 128
)

func parseSourceImportsAndPackage(src string) (pkg string, explicit map[string]string, wildcards []string) {
	explicit = make(map[string]string)
	for rawLine := range strings.SplitSeq(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if rest, ok := strings.CutPrefix(line, "package "); ok {
			if before, _, hasSemi := strings.Cut(strings.TrimSpace(rest), ";"); hasSemi {
				pkg = strings.TrimSpace(before)
			}
			continue
		}
		rest, ok := strings.CutPrefix(line, "import ")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		if afterStatic, isStatic := strings.CutPrefix(rest, "static "); isStatic {
			rest = strings.TrimSpace(afterStatic)
		}
		if before, _, hasSemi := strings.Cut(rest, ";"); hasSemi {
			rest = strings.TrimSpace(before)
		}
		if rest == "" {
			continue
		}
		if before, isWildcard := strings.CutSuffix(rest, ".*"); isWildcard {
			if before != "" {
				wildcards = append(wildcards, before)
			}
			continue
		}
		if idx := strings.LastIndexByte(rest, '.'); idx >= 0 && idx+1 < len(rest) {
			explicit[rest[idx+1:]] = rest
		}
	}
	return pkg, explicit, wildcards
}

func isUpperStart(seg string) bool {
	if seg == "" {
		return false
	}
	return unicode.IsUpper(rune(seg[0]))
}

func resolveStubCandidateClasses(generatedSrc string, unresolved []string, alreadyFetched map[string]bool) (candidates, wildcardSearchPkgs []string) {
	pkg, explicitImports, wildcards := parseSourceImportsAndPackage(generatedSrc)
	seen := make(map[string]struct{})
	seenWildcard := make(map[string]struct{})
	addCandidate := func(fqcn string) {
		fqcn = strings.TrimSpace(fqcn)
		if fqcn == "" || strings.HasPrefix(fqcn, "java.") || alreadyFetched[fqcn] {
			return
		}
		if _, ok := seen[fqcn]; ok {
			return
		}
		seen[fqcn] = struct{}{}
		candidates = append(candidates, fqcn)
	}
	addWildcardPkg := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || strings.HasPrefix(p, "java.") {
			return
		}
		if _, ok := seenWildcard[p]; ok {
			return
		}
		seenWildcard[p] = struct{}{}
		wildcardSearchPkgs = append(wildcardSearchPkgs, p)
	}
	for _, w := range wildcards {
		for _, u := range unresolved {
			if u == w || u == w+".*" {
				addWildcardPkg(w)
			}
		}
	}
	for _, u := range unresolved {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if before, ok := strings.CutSuffix(u, ".*"); ok {
			addWildcardPkg(before)
			continue
		}
		if strings.Contains(u, ".") {
			parts := strings.Split(u, ".")
			if len(parts) >= 2 && isUpperStart(parts[0]) {
				if fullOuter, ok := explicitImports[parts[0]]; ok {
					addCandidate(fullOuter + "$" + strings.Join(parts[1:], "$"))
				}
				if pkg != "" {
					addCandidate(pkg + "." + strings.Join(parts, "$"))
				}
				for _, w := range wildcards {
					addCandidate(w + "." + strings.Join(parts, "$"))
				}
			}
			addCandidate(u)
			if len(parts) >= 3 && isUpperStart(parts[len(parts)-1]) && isUpperStart(parts[len(parts)-2]) {
				addCandidate(strings.Join(parts[:len(parts)-1], ".") + "$" + parts[len(parts)-1])
			}
			continue
		}
		if full, ok := explicitImports[u]; ok {
			addCandidate(full)
		}
		if pkg != "" {
			addCandidate(pkg + "." + u)
		}
		for _, w := range wildcards {
			addCandidate(w + "." + u)
		}
	}
	return candidates, wildcardSearchPkgs
}

func (s *Service) fetchRemoteStubMetadata(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	candidates []string,
	wildcardPkgs []string,
	loaderID string,
	remainingBudget int,
) ([]javagen.StubClassSpec, int64, error) {
	started := time.Now()
	allCandidates := append([]string(nil), candidates...)
	seen := make(map[string]struct{}, len(allCandidates))
	for _, c := range allCandidates {
		seen[c] = struct{}{}
	}
	for _, wp := range wildcardPkgs {
		searchArgs, serr := javainspector.EncodeClassesSearchArgs(javainspector.ClassesSearchRequest{
			Pattern: wp + ".*", Match: "glob", LoaderID: loaderID, Source: "all", Page: 1, PageSize: 32,
		})
		if serr != nil {
			continue
		}
		sResp, rerr := s.InvokeJavaExecHostLayer(ctx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, searchArgs, javainspector.DefaultReadTimeoutMS)
		if rerr != nil || sResp == nil || !sResp.OK {
			continue
		}
		decoded, _, _, derr := javainspector.DecodeJSONPayload(sResp.Data)
		if derr != nil {
			continue
		}
		if rawList, ok := decoded["classes"].([]any); ok {
			for _, rawItem := range rawList {
				m, ok := rawItem.(map[string]any)
				if !ok {
					continue
				}
				cn, _ := m["class_name"].(string)
				cn = strings.TrimSpace(cn)
				if cn == "" {
					continue
				}
				if _, dup := seen[cn]; dup {
					continue
				}
				seen[cn] = struct{}{}
				allCandidates = append(allCandidates, cn)
			}
		}
	}
	if len(allCandidates) == 0 || remainingBudget <= 0 {
		return nil, time.Since(started).Milliseconds(), nil
	}
	if remainingBudget > maxAutoStubClasses {
		remainingBudget = maxAutoStubClasses
	}
	args, err := javainspector.EncodeClassesStubMetadataArgs(javainspector.ClassesStubMetadataRequest{
		ClassNames: allCandidates, LoaderID: loaderID, MaxDepth: 2, MaxClasses: remainingBudget,
	})
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	resp, err := s.InvokeJavaExecHostLayer(ctx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, args, javainspector.DefaultReadTimeoutMS)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	if !resp.OK {
		return nil, time.Since(started).Milliseconds(), &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
	}
	decoded, _, _, err := javainspector.DecodeJSONPayload(resp.Data)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	rawClasses, ok := decoded["classes"]
	if !ok {
		return nil, time.Since(started).Milliseconds(), nil
	}
	b, err := json.Marshal(rawClasses)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	var specs []javagen.StubClassSpec
	if err := json.Unmarshal(b, &specs); err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	return specs, time.Since(started).Milliseconds(), nil
}

func (s *Service) compileSnippetWithAutoStub(
	ctx context.Context,
	site *store.Site,
	parent javaexec.ParentSpec,
	autoStub bool,
	template string,
	imports []string,
	body string,
	source string,
	sourceName string,
	className string,
	targetRelease int,
	jakarta bool,
	cpJars []string,
	trace *hostdeps.PluginRunTrace,
	existingCall *hostdeps.RemotePluginCall,
) (*JavaSnippetCompileData, []javagen.SnippetCompiledClass, error) {
	compileData, compiledClasses, compileErr := s.compileSnippetInternal(
		ctx, site.ID, template, imports, body, source, sourceName, className,
		targetRelease, jakarta, cpJars, nil, trace,
	)
	if compileErr == nil || compileData == nil || !autoStub || len(compileData.UnresolvedTypes) == 0 {
		return compileData, compiledClasses, compileErr
	}
	if strings.TrimSpace(site.Endpoint) == "" && existingCall == nil {
		return compileData, compiledClasses, compileErr
	}

	call := existingCall
	if call == nil {
		c, cerr := s.h.NewRemotePluginClient(ctx, site.ID, max(s.h.PingTimeout(), 15*time.Second))
		if cerr != nil {
			trace.Add("compile", "warn", "Auto-stub skipped: target session unavailable", map[string]any{"error": cerr.Error()})
			return compileData, compiledClasses, compileErr
		}
		call = c
		defer call.Cancel()
	}

	loaderID := ""
	if parent.Kind == "loader" {
		loaderID = strings.TrimSpace(parent.LoaderID)
	}
	collectedMap := make(map[string]javagen.StubClassSpec)
	attemptedCandidates := make(map[string]bool)
	var totalStubFetchMS int64

	for round := 1; round <= maxAutoStubRounds; round++ {
		if len(compileData.UnresolvedTypes) == 0 || len(collectedMap) >= maxAutoStubClasses {
			break
		}
		candidates, wildcardPkgs := resolveStubCandidateClasses(compileData.GeneratedSource, compileData.UnresolvedTypes, attemptedCandidates)
		if len(candidates) == 0 && len(wildcardPkgs) == 0 {
			break
		}
		for _, c := range candidates {
			attemptedCandidates[c] = true
		}
		trace.Add("compile", "info", fmt.Sprintf("Auto-stub round %d: fetching metadata from target JVM", round), map[string]any{
			"candidates": candidates, "wildcard_pkgs": wildcardPkgs, "loader_id": loaderID,
		})
		specs, fetchMS, ferr := s.fetchRemoteStubMetadata(call.Ctx, call.Site, call.Keys, call.Sess, candidates, wildcardPkgs, loaderID, maxAutoStubClasses-len(collectedMap))
		totalStubFetchMS += fetchMS
		if ferr != nil {
			trace.Add("compile", "warn", fmt.Sprintf("Auto-stub round %d metadata fetch failed: %s", round, ferr.Error()), nil)
			break
		}
		added := 0
		for _, sp := range specs {
			cn := strings.TrimSpace(sp.ClassName)
			if cn == "" {
				continue
			}
			if _, exists := collectedMap[cn]; exists {
				continue
			}
			if len(collectedMap) >= maxAutoStubClasses {
				break
			}
			collectedMap[cn] = sp
			added++
		}
		if added == 0 {
			trace.Add("compile", "info", fmt.Sprintf("Auto-stub round %d yielded no new classes; stopping", round), nil)
			break
		}
		stubNames := make([]string, 0, len(collectedMap))
		for cn := range collectedMap {
			stubNames = append(stubNames, cn)
		}
		slices.Sort(stubNames)
		stubSlice := make([]javagen.StubClassSpec, 0, len(stubNames))
		for _, cn := range stubNames {
			stubSlice = append(stubSlice, collectedMap[cn])
		}
		compileData, compiledClasses, compileErr = s.compileSnippetInternal(
			ctx, site.ID, template, imports, body, source, sourceName, className,
			targetRelease, jakarta, cpJars, stubSlice, trace,
		)
		if compileData != nil {
			compileData.StubFetchMS = totalStubFetchMS
			if len(compileData.GeneratedStubClasses) == 0 && len(stubNames) > 0 {
				compileData.GeneratedStubClasses = stubNames
			}
		}
		if compileErr == nil {
			trace.Add("compile", "success", fmt.Sprintf("Auto-stub succeeded on round %d with %d stub class(es)", round, len(stubSlice)), map[string]any{
				"generated_stub_classes": stubNames, "stub_fetch_ms": totalStubFetchMS,
			})
			break
		}
	}
	if compileData != nil && totalStubFetchMS > 0 {
		compileData.StubFetchMS = totalStubFetchMS
	}
	return compileData, compiledClasses, compileErr
}

func resolveSnippetTemplate(template, mode string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(template))
	m := strings.ToLower(strings.TrimSpace(mode))
	if t != "" && m != "" && t != m {
		return "", &javaexec.Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("conflicting snippet template %q and mode %q", template, mode),
		}
	}
	resolved := t
	if resolved == "" {
		resolved = m
	}
	if resolved != "" && resolved != "auto" && resolved != "body" && resolved != "class" {
		return "", &javaexec.Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("unsupported snippet template %q (expected auto, body, or class)", resolved),
		}
	}
	return resolved, nil
}
