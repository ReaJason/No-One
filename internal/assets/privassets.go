package assets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const (
	PrivChainEfs   = "priv.chain.efs"
	PrivChainPrint = "priv.chain.print"
	PrivChainAppx  = "priv.chain.appx"

	PrivChainRiskStandard = "standard"
	PrivChainRiskFileDrop = "file_drop"

	PrivChainMaxBytes = 48 * 1024
)

type PrivChainDescriptor struct {
	ID                    string
	Platform              string
	Technique             string
	RiskClass             string
	Priority              int
	MinBuild              int
	MaxBuild              int
	SupportedBuilds       []int
	RuntimeBuildDiscovery bool
	MaxBytes              int
	DistPath              string
	SourcePaths           []string
}

type PrivChainArtifact struct {
	Descriptor PrivChainDescriptor
	Payload    []byte
	SHA256Hex  string
}

var windowsPrivChains = []PrivChainDescriptor{
	{
		ID:        PrivChainEfs,
		Platform:  OSWindows,
		Technique: "efsrpc",
		RiskClass: PrivChainRiskStandard,
		Priority:  80,
		MinBuild:  6002,
		MaxBuild:  19041,
		MaxBytes:  PrivChainMaxBytes,
		DistPath:  "dist/priv/PrivChainEfs.dll",
		SourcePaths: []string{
			"runtimes/plugins/priv_chains/windows/EfsChain.cs",
			"runtimes/plugins/priv_chains/windows/EfsChain.csproj",
			"runtimes/plugins/priv_chains/windows/common/ChainNative.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainPipe.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainRpc.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainProtocol.cs",
		},
	},
	{
		ID:        PrivChainPrint,
		Platform:  OSWindows,
		Technique: "printspooler",
		RiskClass: PrivChainRiskStandard,
		Priority:  50,
		MinBuild:  9200,
		MaxBuild:  20348,
		MaxBytes:  PrivChainMaxBytes,
		DistPath:  "dist/priv/PrivChainPrint.dll",
		SourcePaths: []string{
			"runtimes/plugins/priv_chains/windows/PrintChain.cs",
			"runtimes/plugins/priv_chains/windows/PrintChain.csproj",
			"runtimes/plugins/priv_chains/windows/common/ChainNative.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainPipe.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainRpc.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainProtocol.cs",
		},
	},
	{
		ID:                    PrivChainAppx,
		Platform:              OSWindows,
		Technique:             "appxrpc",
		RiskClass:             PrivChainRiskStandard,
		Priority:              40,
		RuntimeBuildDiscovery: true,
		MaxBytes:              PrivChainMaxBytes,
		DistPath:              "dist/priv/PrivChainAppx.dll",
		SourcePaths: []string{
			"runtimes/plugins/priv_chains/windows/AppxChain.cs",
			"runtimes/plugins/priv_chains/windows/AppxChain.csproj",
			"runtimes/plugins/priv_chains/windows/common/AppxCatalog.cs",
			"runtimes/plugins/priv_chains/windows/common/AppxRpc.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainNative.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainPipe.cs",
			"runtimes/plugins/priv_chains/windows/common/ChainProtocol.cs",
		},
	},
}

func ListWindowsPrivChains() []PrivChainDescriptor {
	out := make([]PrivChainDescriptor, len(windowsPrivChains))
	for index := range windowsPrivChains {
		out[index] = clonePrivChainDescriptor(windowsPrivChains[index])
	}
	return out
}

func ResolveWindowsPrivChain(chainID string) (PrivChainArtifact, error) {
	for _, descriptor := range windowsPrivChains {
		if descriptor.ID != chainID {
			continue
		}
		descriptor = clonePrivChainDescriptor(descriptor)
		payload, err := readCached(descriptor.DistPath)
		if err != nil {
			return PrivChainArtifact{}, fmt.Errorf("read embedded privilege chain %s: %w", chainID, err)
		}
		if len(payload) > descriptor.MaxBytes {
			return PrivChainArtifact{}, fmt.Errorf("privilege chain %s is %d bytes, exceeds %d bytes", chainID, len(payload), descriptor.MaxBytes)
		}
		digest := sha256.Sum256(payload)
		return PrivChainArtifact{
			Descriptor: descriptor,
			Payload:    append([]byte(nil), payload...),
			SHA256Hex:  hex.EncodeToString(digest[:]),
		}, nil
	}
	return PrivChainArtifact{}, fmt.Errorf("unknown Windows privilege chain %q", chainID)
}

func WindowsPrivChainIDs() []string {
	out := make([]string, 0, len(windowsPrivChains))
	for _, descriptor := range windowsPrivChains {
		out = append(out, descriptor.ID)
	}
	return out
}

func clonePrivChainDescriptor(descriptor PrivChainDescriptor) PrivChainDescriptor {
	descriptor.SupportedBuilds = append([]int(nil), descriptor.SupportedBuilds...)
	descriptor.SourcePaths = append([]string(nil), descriptor.SourcePaths...)
	return descriptor
}
