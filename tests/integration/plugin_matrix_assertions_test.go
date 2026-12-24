package integration_test

import (
	"testing"

	"noone/internal/assets"
	"noone/internal/dotnetcontainer"
)

func assertFullPluginVariantsCoverRuntime(
	t *testing.T,
	runtime string,
	suiteLabel string,
	targetVersion string,
	variants map[string]string,
) {
	t.Helper()
	supported := make(map[string]map[string]bool)
	supportedOnLinux := make(map[string]bool)
	for _, spec := range assets.AllPluginVariants() {
		if spec.Runtime != runtime {
			continue
		}
		if dotnetcontainer.IsInternalPluginID(spec.PluginID) {
			continue
		}
		if supported[spec.PluginID] == nil {
			supported[spec.PluginID] = make(map[string]bool)
		}
		supported[spec.PluginID][spec.VariantID] = true
		if len(spec.OSFamilies) == 0 {
			supportedOnLinux[spec.PluginID] = true
			continue
		}
		for _, family := range spec.OSFamilies {
			if family == assets.OSLinux || family == assets.OSUnix {
				supportedOnLinux[spec.PluginID] = true
				break
			}
		}
	}
	for pluginID := range supported {
		if !supportedOnLinux[pluginID] {
			delete(supported, pluginID)
		}
	}
	if len(variants) != len(supported) {
		t.Fatalf("%s %s expected %d builtin plugin variant assertions for runtime %q, got %d: %v",
			suiteLabel, targetVersion, len(supported), runtime, len(variants), variants)
	}
	for pluginID, validVariants := range supported {
		gotVariant, ok := variants[pluginID]
		if !ok {
			t.Fatalf("%s %s missing builtin plugin %q in expectedPluginVariants: %v",
				suiteLabel, targetVersion, pluginID, variants)
		}
		if !validVariants[gotVariant] {
			t.Fatalf("%s %s plugin %q variant = %q is not registered for runtime %q",
				suiteLabel, targetVersion, pluginID, gotVariant, runtime)
		}
	}
}
