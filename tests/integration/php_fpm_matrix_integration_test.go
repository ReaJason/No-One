package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	phpFPMGateValue      = "php-fpm-matrix-gate"
	phpFPMWebRoot        = "/var/www/html"
	phpFPMConcurrencyEnv = "NOONE_PHP_FPM_MATRIX_CONCURRENCY"
	phpFPMNginxImage     = "nginx:stable-alpine"
	phpFPMServiceAlias   = "php-fpm"
)

const phpFPMNginxConf = `server {
    listen 80;
    server_name _;
    root /var/www/html;
    client_max_body_size 16m;

    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /var/www/html$fastcgi_script_name;
        fastcgi_pass php-fpm:9000;
    }
}
`

const phpFPMUserINIConf = "user_ini.cache_ttl = 0\n"

var phpFPMTargets = []phpMatrixTarget{
	{
		version:              "5.6-fpm",
		image:                "php:5.6-fpm-alpine",
		phpPrefix:            "5.6.",
		expectedSAPI:         "fpm-fcgi",
		expectedServerPrefix: "nginx",
	},
	{
		version:                "7.4-fpm",
		image:                  "php:7.4-fpm-alpine",
		phpPrefix:              "7.4.",
		expectedSAPI:           "fpm-fcgi",
		expectedServerPrefix:   "nginx",
		fullPlugins:            true,
		expectedPluginVariants: php53PluginVariants,
		portScanTargetPort:     9000,
		httpRepeaterBaseURL:    "http://nginx",
		procNameHints:          []string{"php-fpm"},
	},
	{
		version:              "8.0-fpm",
		image:                "php:8.0-fpm-alpine",
		phpPrefix:            "8.0.",
		expectedSAPI:         "fpm-fcgi",
		expectedServerPrefix: "nginx",
	},
	{
		version:                "8.4-fpm",
		image:                  "php:8.4-fpm-alpine",
		phpPrefix:              "8.4.",
		expectedSAPI:           "fpm-fcgi",
		expectedServerPrefix:   "nginx",
		fullPlugins:            true,
		expectedPluginVariants: php80LinuxPluginVariants,
		portScanTargetPort:     9000,
		httpRepeaterBaseURL:    "http://nginx",
		procNameHints:          []string{"php-fpm"},
	},
	{
		version:              "8.5-fpm",
		image:                "php:8.5-fpm-alpine",
		phpPrefix:            "8.5.",
		expectedSAPI:         "fpm-fcgi",
		expectedServerPrefix: "nginx",
	},
}

func startPHPFPMMatrixContainer(t *testing.T, ctx context.Context, target phpMatrixTarget) *phpMatrixContainer {
	t.Helper()
	netw, err := tcnetwork.New(ctx)
	if err != nil {
		t.Fatalf("create docker network for %s: %v", target.image, err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
		defer cancel()
		_ = netw.Remove(cleanCtx)
	})

	fpmOpts := []testcontainers.ContainerCustomizer{
		tcnetwork.WithNetwork([]string{phpFPMServiceAlias}, netw),
		testcontainers.WithExposedPorts("9000/tcp"),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: phpFPMWebRoot + "/" + phpMatrixBusinessName,
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: phpFPMWebRoot + "/" + phpMatrixPrependSubdir + "/" + phpMatrixBusinessName,
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(phpFPMUserINIConf),
				ContainerFilePath: "/usr/local/etc/php/conf.d/zz-noone-matrix.ini",
				FileMode:          0o644,
			},
		),
		testcontainers.WithWaitStrategy(
			wait.ForListeningPort("9000/tcp").WithStartupTimeout(phpMatrixStartWait),
		),
		testcontainers.WithLogger(tclog.TestLogger(t)),
	}
	if target.platform != "" {
		fpmOpts = append(fpmOpts, testcontainers.WithImagePlatform(target.platform))
	}
	fpmCtr, err := testcontainers.Run(ctx, target.image, fpmOpts...)
	testcontainers.CleanupContainer(t, fpmCtr)
	if err != nil {
		t.Fatalf("start php-fpm %s: %v\n%s", target.image, err, readContainerLogs(fpmCtr))
	}

	nginxOpts := []testcontainers.ContainerCustomizer{
		tcnetwork.WithNetwork([]string{"nginx"}, netw),
		testcontainers.WithExposedPorts(phpMatrixPort),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(phpFPMNginxConf),
				ContainerFilePath: "/etc/nginx/conf.d/default.conf",
				FileMode:          0o644,
			},
		),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/" + phpMatrixBusinessName).
				WithPort(phpMatrixPort).
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithResponseMatcher(javaMatrixBusinessResponseOK).
				WithStartupTimeout(phpMatrixStartWait),
		),
		testcontainers.WithLogger(tclog.TestLogger(t)),
	}
	if daemonHost, err := resolveDockerDaemonHost(ctx); err == nil && isLoopbackDockerHost(daemonHost) {
		nginxOpts = append(nginxOpts, testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			if hc.PortBindings == nil {
				hc.PortBindings = network.PortMap{}
			}
			hc.PortBindings[network.MustParsePort(phpMatrixPort)] = []network.PortBinding{
				{HostIP: netip.MustParseAddr("127.0.0.1")},
			}
		}))
	}
	nginxCtr, err := testcontainers.Run(ctx, phpFPMNginxImage, nginxOpts...)
	testcontainers.CleanupContainer(t, nginxCtr)
	if err != nil {
		t.Fatalf("start nginx for %s: %v\nnginx:\n%s\nphp-fpm:\n%s",
			target.image, err, readContainerLogs(nginxCtr), readContainerLogs(fpmCtr))
	}

	host, err := nginxCtr.Host(ctx)
	if err != nil {
		t.Fatalf("resolve nginx host for %s: %v", target.image, err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	mappedPort, err := nginxCtr.MappedPort(ctx, phpMatrixPort)
	if err != nil {
		t.Fatalf("resolve nginx mapped port for %s: %v", target.image, err)
	}
	return &phpMatrixContainer{
		ctr:         nginxCtr,
		fileCtr:     fpmCtr,
		baseURL:     fmt.Sprintf("http://%s:%s", host, mappedPort.Port()),
		webRoot:     phpFPMWebRoot,
		prependMode: phpPrependUserINI,
	}
}

func TestPHPFPMMatrixScriptToDiagnostics(t *testing.T) {
	runPHPContainerMatrix(t, phpMatrixSuiteConfig{
		sitePrefix:     "PHP-FPM",
		gateValue:      phpFPMGateValue,
		concurrencyEnv: phpFPMConcurrencyEnv,
		targets:        phpFPMTargets,
		profiles:       phpDefaultProfiles,
		start:          startPHPFPMMatrixContainer,
	})
}
