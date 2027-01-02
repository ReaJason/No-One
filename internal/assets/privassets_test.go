package assets_test

import (
	"slices"
	"testing"

	"noone/internal/assets"
)

func TestListWindowsPrivChainsReturnsIndependentDescriptors(t *testing.T) {
	descriptors := assets.ListWindowsPrivChains()
	appxIndex := slices.IndexFunc(descriptors, func(descriptor assets.PrivChainDescriptor) bool {
		return descriptor.ID == assets.PrivChainAppx
	})
	if appxIndex < 0 {
		t.Fatalf("Windows privilege chain list is missing %s", assets.PrivChainAppx)
	}
	appx := &descriptors[appxIndex]
	if appx.MinBuild != 0 || appx.MaxBuild != 0 {
		t.Fatalf("AppX range = %d-%d, want 0-0", appx.MinBuild, appx.MaxBuild)
	}
	if !appx.RuntimeBuildDiscovery {
		t.Fatalf("AppX runtime build discovery is disabled")
	}
	if len(appx.SupportedBuilds) != 0 {
		t.Fatalf("AppX supported builds = %v, want empty", appx.SupportedBuilds)
	}
	appx.SourcePaths[0] = "mutated"

	reloaded := assets.ListWindowsPrivChains()
	reloadedAppx := reloaded[appxIndex]
	if reloadedAppx.SourcePaths[0] == "mutated" {
		t.Fatalf("global source paths changed after caller mutation: %v", reloadedAppx.SourcePaths)
	}
	if !slices.Contains(reloadedAppx.SourcePaths, "runtimes/plugins/priv_chains/windows/common/AppxCatalog.cs") {
		t.Fatalf("AppX catalog source is missing from %v", reloadedAppx.SourcePaths)
	}

	artifact, err := assets.ResolveWindowsPrivChain(assets.PrivChainAppx)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Descriptor.SourcePaths[0] = "mutated"
	reloadedArtifact, err := assets.ResolveWindowsPrivChain(assets.PrivChainAppx)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedArtifact.Descriptor.SourcePaths[0] == "mutated" {
		t.Fatalf("artifact source paths changed after caller mutation: %v", reloadedArtifact.Descriptor.SourcePaths)
	}
}
