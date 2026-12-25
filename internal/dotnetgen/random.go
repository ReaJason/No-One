package dotnetgen

import (
	"crypto/rand"
	"math/big"
)

var (
	// Non-framework prefixes so DotNetContainerShared.ComponentIsProtected never blocks removal.
	randomNamespaces = []string{
		"Newtonsoft.Json.Serialization.Internal",
		"Serilog.Formatting.Diagnostics",
		"Polly.Registry.Infrastructure",
		"AutoMapper.Internal.Execution",
		"Dapper.Contrib.Internal",
		"StackExchange.Utils.Diagnostics",
		"FluentValidation.Internal.Routing",
		"NLog.Internal.Pipeline",
	}
	randomClassPrefixes = []string{
		"Request",
		"Context",
		"Pipeline",
		"Session",
		"Telemetry",
		"Diagnostics",
		"Routing",
		"Metadata",
		"Dispatch",
		"Endpoint",
		"Transport",
		"Runtime",
	}
	randomClassMiddles = []string{
		"Adapter",
		"Bridge",
		"Monitor",
		"Tracker",
		"Resolver",
		"Observer",
		"Broker",
		"Coordinator",
		"Inspector",
		"Gateway",
	}
)

func sampleItem(items []string) string {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(items))))
	if err != nil {
		return items[0]
	}
	return items[n.Int64()]
}

func sampleNamespace() string {
	return sampleItem(randomNamespaces)
}

func componentClassSuffix(component string) string {
	switch component {
	case ComponentHTTPModule:
		return "Module"
	case ComponentHTTPHandler:
		return "Handler"
	case ComponentMVCRoute:
		return "Route"
	case ComponentMVCController:
		return "Controller"
	case ComponentMVCFilter:
		return "Filter"
	case ComponentVirtualPath:
		return "PathProvider"
	case ComponentMiddleware:
		return "Middleware"
	case ComponentEndpoint:
		return "EndpointDataSource"
	case ComponentStartupFilter:
		return "StartupFilter"
	default:
		return "Component"
	}
}

func sampleClassName(component string) string {
	return sampleItem(randomClassPrefixes) + sampleItem(randomClassMiddles) + componentClassSuffix(component)
}

func resolveIdentity(opts Options) Options {
	if opts.ClassName != "" && opts.Namespace == "" {
		opts.Namespace = "NoOne.Generated"
	}
	if opts.ClassName == "" {
		opts.ClassName = sampleClassName(opts.Component)
		if opts.Namespace == "" {
			opts.Namespace = sampleNamespace()
		}
	}
	if opts.Component == ComponentMVCController {
		opts.ClassName = mvcControllerClassName(opts)
	}
	if opts.AssemblyName == "" {
		opts.AssemblyName = opts.ClassName
	}
	return opts
}
