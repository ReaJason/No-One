package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	phpApacheGateValue      = "php-apache-matrix-gate"
	phpApacheWebRoot        = "/var/www/html"
	phpApacheConcurrencyEnv = "NOONE_PHP_APACHE_MATRIX_CONCURRENCY"
	phpApacheErrorLogs      = "tail -n 40 /var/log/apache2/error.log 2>/dev/null"
)

// Representative targets per PHP plugin variant tier (5.3 & 7.4 -> php53-universal,
// 8.0 & 8.4 -> php80-*) run the full 6-plugin action suite.
// vulhub/php:5.3-apache and vulhub/php:5.5-apache are linux/amd64-only images
// (official php:5.5-apache uses a legacy application/octet-stream config mediaType that fails to extract under Docker 29 containerd image store).
var phpApacheTargets = []phpMatrixTarget{
	{
		version:                "5.3",
		image:                  "vulhub/php:5.3-apache",
		platform:               "linux/amd64",
		phpPrefix:              "5.3.",
		expectedSAPI:           "apache2handler",
		expectedServerPrefix:   "Apache",
		fullPlugins:            true,
		expectedPluginVariants: php53PluginVariants,
		expectBash:             true,
		portScanTargetPort:     80,
		procNameHints:          []string{"apache2"},
	},
	{
		version:              "5.5",
		image:                "vulhub/php:5.5-apache",
		platform:             "linux/amd64",
		phpPrefix:            "5.5.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:              "5.6",
		image:                "php:5.6-apache",
		phpPrefix:            "5.6.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:              "7.0",
		image:                "php:7.0-apache",
		phpPrefix:            "7.0.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:              "7.2",
		image:                "php:7.2-apache",
		phpPrefix:            "7.2.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:                "7.4",
		image:                  "php:7.4-apache",
		phpPrefix:              "7.4.",
		expectedSAPI:           "apache2handler",
		expectedServerPrefix:   "Apache",
		fullPlugins:            true,
		expectedPluginVariants: php53PluginVariants,
		expectBash:             true,
		portScanTargetPort:     80,
		procNameHints:          []string{"apache2"},
	},
	{
		version:                "8.0",
		image:                  "php:8.0-apache",
		phpPrefix:              "8.0.",
		expectedSAPI:           "apache2handler",
		expectedServerPrefix:   "Apache",
		fullPlugins:            true,
		expectedPluginVariants: php80LinuxPluginVariants,
		expectBash:             true,
		portScanTargetPort:     80,
		procNameHints:          []string{"apache2"},
	},
	{
		version:              "8.1",
		image:                "php:8.1-apache",
		phpPrefix:            "8.1.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:              "8.2",
		image:                "php:8.2-apache",
		phpPrefix:            "8.2.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:              "8.3",
		image:                "php:8.3-apache",
		phpPrefix:            "8.3.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
	{
		version:                "8.4",
		image:                  "php:8.4-apache",
		phpPrefix:              "8.4.",
		expectedSAPI:           "apache2handler",
		expectedServerPrefix:   "Apache",
		fullPlugins:            true,
		expectedPluginVariants: php80LinuxPluginVariants,
		expectBash:             true,
		portScanTargetPort:     80,
		procNameHints:          []string{"apache2"},
	},
	{
		version:              "8.5",
		image:                "php:8.5-apache",
		phpPrefix:            "8.5.",
		expectedSAPI:         "apache2handler",
		expectedServerPrefix: "Apache",
	},
}

var phpDefaultProfiles = []phpMatrixProfile{
	{name: "standalone"},
	{name: "prepend"},
}

func startPHPApacheMatrixContainer(t *testing.T, ctx context.Context, target phpMatrixTarget) *phpMatrixContainer {
	t.Helper()
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(phpMatrixBusinessPage),
			ContainerFilePath: phpApacheWebRoot + "/" + phpMatrixBusinessName,
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(phpMatrixBusinessPage),
			ContainerFilePath: phpApacheWebRoot + "/" + phpMatrixPrependSubdir + "/" + phpMatrixBusinessName,
			FileMode:          0o644,
		},
	}
	return startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot:     phpApacheWebRoot,
		prependMode: phpPrependHTAccess,
		logCmd:      phpApacheErrorLogs,
		files:       files,
	})
}

func TestPHPApacheMatrixScriptToDiagnostics(t *testing.T) {
	runPHPContainerMatrix(t, phpMatrixSuiteConfig{
		sitePrefix:     "PHP Apache",
		gateValue:      phpApacheGateValue,
		concurrencyEnv: phpApacheConcurrencyEnv,
		targets:        phpApacheTargets,
		profiles:       phpDefaultProfiles,
		start:          startPHPApacheMatrixContainer,
	})
}
