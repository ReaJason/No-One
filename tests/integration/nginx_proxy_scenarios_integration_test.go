package integration_test

import (
	"context"
	"net"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/handshake"
)

func TestNginxReverseProxyAndLoadBalancerScenarios(t *testing.T) {
	javaMatrixRequireDocker(t)
	requireContainerMatrixTimeoutBudget(t, 12*time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), nginxProxyTimeout)
	defer cancel()
	suite := startNginxProxySuite(t, ctx)
	defer func() {
		if t.Failed() {
			t.Logf("nginx proxy diagnostics:\n%s", suite.diagnostics())
		}
	}()
	t.Run("OnlyGET", func(t *testing.T) {
		runNginxOnlyGETScenarios(t, ctx, suite)
	})
	t.Run("LoadBalancer", func(t *testing.T) {
		runNginxLoadBalancerScenarios(t, ctx, suite)
	})
	t.Run("ConnectionClose", func(t *testing.T) {
		runNginxConnectionCloseScenarios(t, ctx, suite)
	})
	t.Run("StripUnknownResponseHeaders", func(t *testing.T) {
		runNginxHeaderStripScenarios(t, ctx, suite)
	})
	t.Run("CascadedLoadBalancers", func(t *testing.T) {
		runNginxCascadedLoadBalancerScenarios(t, ctx, suite)
	})
}

func runNginxOnlyGETScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("POSTProbe", func(t *testing.T) {
		for _, port := range []int{nginxPortOnlyGETNodeWS, nginxPortOnlyGETNodeDuplex, nginxPortOnlyGETPHP} {
			assertNginxPOSTBlocked(t, ctx, suite.url(port)+"/__probe")
		}
	})
	t.Run("Node_GET_WebSocket", func(t *testing.T) {
		t.Run("BuiltinHeader", func(t *testing.T) {
			assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortOnlyGETNodeWS)+"/business")
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-only-get-ws-header",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
				port:    nginxPortOnlyGETNodeWS,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, 128*1024, 4)
		})
		t.Run("CustomQuery", func(t *testing.T) {
			profile := nginxGETQueryProfile("nginx-get-query-header", false)
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-only-get-ws-query",
				runtime: "nodejs",
				profile: &profile,
				port:    nginxPortOnlyGETNodeWS,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, 128*1024, 4)
		})
	})
	t.Run("Node_GET_HTTPDuplex", func(t *testing.T) {
		assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortOnlyGETNodeDuplex)+"/business")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-only-get-duplex",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
			port:    nginxPortOnlyGETNodeDuplex,
			deploy:  []string{"node-a"},
		})
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
		assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 128*1024, 6)
	})
	t.Run("PHPFPM_GET", func(t *testing.T) {
		assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortOnlyGETPHP)+"/__probe")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-only-get-php",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
			port:    nginxPortOnlyGETPHP,
			deploy:  []string{"php-a"},
		})
		assertNginxPHPFixture(t, ctx, fixture)
	})
}

func runNginxLoadBalancerScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	for _, basePolicy := range nginxLoadPolicies() {
		policy := basePolicy
		t.Run(policy.name, func(t *testing.T) {
			if policy.pinKind == "ip" || policy.pinKind == "hash" {
				policy.nodeKeyA, policy.nodeKeyB = suite.discoverRouteKeys(t, ctx, policy.nodePort, policy.pinKind, "node")
				policy.phpKeyA, policy.phpKeyB = suite.discoverRouteKeys(t, ctx, policy.phpPort, policy.pinKind, "php")
			} else {
				assertNginxBothNodesReachable(t, ctx, suite, policy.nodePort, "node")
				assertNginxBothNodesReachable(t, ctx, suite, policy.phpPort, "php")
			}

			for _, rt := range []struct {
				label      string
				runtime    string
				nodePrefix string
				port       int
			}{
				{label: "Node", runtime: "nodejs", nodePrefix: "node", port: policy.nodePort},
				{label: "PHP", runtime: "php", nodePrefix: "php", port: policy.phpPort},
			} {
				t.Run(rt.label+"_SingleNodeDeployed", func(t *testing.T) {
					runNginxLoadSingle(t, ctx, suite, policy, rt.runtime, rt.nodePrefix, rt.port)
				})
				t.Run(rt.label+"_MultiNodeDeployed", func(t *testing.T) {
					runNginxLoadMulti(t, ctx, suite, policy, rt.runtime, rt.nodePrefix, rt.port)
				})
			}
		})
	}
}

func runNginxLoadSingle(
	t *testing.T,
	ctx context.Context,
	suite *nginxProxySuite,
	policy nginxLoadPolicy,
	runtime string,
	nodePrefix string,
	port int,
) {
	t.Helper()
	keyA := nginxPolicyKey(policy, runtime, "a")
	headers, query := nginxRouteKeyFor(policy, keyA)
	fixture := suite.createSite(t, ctx, nginxSiteSpec{
		name:    "nginx-lb-" + nodePrefix + "-" + policy.name + "-single",
		runtime: runtime,
		profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
		port:    port,
		headers: headers,
		query:   query,
		deploy:  []string{nodePrefix + "-a"},
	})
	if runtime == "nodejs" {
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxNodeFullChain(t, ctx, fixture, 128*1024, 4)
	} else {
		assertNginxPHPFixture(t, ctx, fixture)
	}
	if policy.pinKind != "" {
		missHeaders, missQuery := nginxRouteKeyFor(policy, nginxPolicyKey(policy, runtime, "b"))
		missFixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-lb-" + nodePrefix + "-" + policy.name + "-miss",
			runtime: runtime,
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    port,
			headers: missHeaders,
			query:   missQuery,
			deploy:  []string{nodePrefix + "-a"},
		})
		assertNginxRouteKeyMissFailsFast(t, ctx, missFixture)
	}
}

func runNginxLoadMulti(
	t *testing.T,
	ctx context.Context,
	suite *nginxProxySuite,
	policy nginxLoadPolicy,
	runtime string,
	nodePrefix string,
	port int,
) {
	t.Helper()
	keyA := nginxPolicyKey(policy, runtime, "a")
	keyB := nginxPolicyKey(policy, runtime, "b")
	headers, query := nginxRouteKeyFor(policy, keyA)
	fixture := suite.createSite(t, ctx, nginxSiteSpec{
		name:    "nginx-lb-" + nodePrefix + "-" + policy.name + "-multi",
		runtime: runtime,
		profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
		port:    port,
		headers: headers,
		query:   query,
		deploy:  []string{nodePrefix + "-a", nodePrefix + "-b"},
	})
	assertNginxConnected(t, ctx, fixture, runtime)
	if policy.pinKind == "" {
		assertNginxSnapshotHostnameSpread(t, ctx, fixture)
		assertNginxRepeatedConnectivity(t, ctx, fixture, runtime, 8)
	} else {
		suite.assertRouteProbe(t, ctx, port, policy.pinKind, keyA, nodePrefix+"-a")
		hostA := collectNginxSnapshotHostname(t, ctx, fixture)
		updateNginxRouteKey(t, ctx, fixture, policy, keyB)
		suite.assertRouteProbe(t, ctx, port, policy.pinKind, keyB, nodePrefix+"-b")
		assertNginxReachableAndCollected(t, ctx, fixture, runtime)
		hostB := collectNginxSnapshotHostname(t, ctx, fixture)
		if hostA == hostB {
			t.Fatalf("pinned %s route keys reached the same upstream host %q", runtime, hostA)
		}
		repeat := 6
		if runtime == "nodejs" {
			repeat = 8
		}
		assertNginxRepeatedConnectivity(t, ctx, fixture, runtime, repeat)
	}
	if runtime == "nodejs" {
		assertNginxNodeFullChain(t, ctx, fixture, 256*1024, 6)
		return
	}
	assertNginxPHPStreamlessFallback(t, ctx, fixture)
	assertNginxPluginSuite(t, ctx, fixture, "php")
}

func runNginxConnectionCloseScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	for _, tc := range []struct {
		name     string
		slug     string
		nodePort int
		phpPort  int
	}{
		{name: "HTTP11_ConnectionClose", slug: "http11", nodePort: nginxPortCloseHTTP11Node, phpPort: nginxPortCloseHTTP11PHP},
		{name: "HTTP10_ConnectionClose", slug: "http10", nodePort: nginxPortCloseHTTP10Node, phpPort: nginxPortCloseHTTP10PHP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			address := net.JoinHostPort(suite.host, suite.ports[tc.nodePort])
			assertNginxRawConnectionClose(t, ctx, address)
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-close-" + tc.slug + "-node",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    tc.nodePort,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 256*1024, 4)

			phpFixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-close-" + tc.slug + "-php",
				runtime: "php",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    tc.phpPort,
				deploy:  []string{"php-a"},
			})
			assertNginxPHPFixture(t, ctx, phpFixture)
		})
	}
}

func runNginxHeaderStripScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("CustomHeaderResponseCarrierRejected", func(t *testing.T) {
		assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStandardNode)+"/__probe")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-strip-header-reject",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
			port:    nginxPortStripStandardNode,
			deploy:  []string{"node-a"},
		})
		assertNginxProtocolRejected(t, ctx, fixture, 12*time.Second)
	})
	t.Run("BodyResponseProfiles_WS_And_Duplex", func(t *testing.T) {
		for _, profileID := range []string{"nnep-http-raw-v1", "nnep-json-api-v1"} {
			t.Run(profileID, func(t *testing.T) {
				assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStandardNode)+"/__probe")
				wsFixture := suite.createSite(t, ctx, nginxSiteSpec{
					name:    "nginx-strip-ws-" + profileID,
					runtime: "nodejs",
					profile: nginxBuiltinProfile(t, profileID),
					port:    nginxPortStripStandardNode,
					deploy:  []string{"node-a"},
				})
				assertNginxConnected(t, ctx, wsFixture, "nodejs")
				assertNginxTransportUpgrade(t, ctx, wsFixture, "auto", handshake.TransportWebSocket)
				assertNginxStreamWithPlugins(t, ctx, wsFixture, handshake.TransportWebSocket, 128*1024, 4)

				assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStrictNode)+"/__probe")
				duplexFixture := suite.createSite(t, ctx, nginxSiteSpec{
					name:    "nginx-strip-duplex-" + profileID,
					runtime: "nodejs",
					profile: nginxBuiltinProfile(t, profileID),
					port:    nginxPortStripStrictNode,
					deploy:  []string{"node-a"},
				})
				assertNginxConnected(t, ctx, duplexFixture, "nodejs")
				assertNginxTransportUpgrade(t, ctx, duplexFixture, "auto", handshake.TransportHTTPDuplex)
				assertNginxStreamWithPlugins(t, ctx, duplexFixture, handshake.TransportHTTPDuplex, 128*1024, 4)
			})
		}
	})
	t.Run("GET_SetCookieResponseCarrier", func(t *testing.T) {
		assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripGETNode)+"/__probe")
		profile := nginxGETQueryProfile("nginx-get-cookie-response", true)
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-strip-get-cookie",
			runtime: "nodejs",
			profile: &profile,
			port:    nginxPortStripGETNode,
			deploy:  []string{"node-a"},
		})
		assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortStripGETNode)+"/business")
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
		assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, 128*1024, 4)
	})
	t.Run("PHPFPM_BodyResponse", func(t *testing.T) {
		assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStrictPHP)+"/__probe")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-strip-php",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    nginxPortStripStrictPHP,
			deploy:  []string{"php-a"},
		})
		assertNginxPHPFixture(t, ctx, fixture)
	})
}

func runNginxCascadedLoadBalancerScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("DefaultProxyPass_BothTiers", func(t *testing.T) {
		assertNginxCascadedTopologyReachable(t, ctx, suite, nginxPortCascadeDefaultNode, "node")
		assertNginxRawWebSocketUpgradeBlocked(t, ctx, net.JoinHostPort(suite.host, suite.ports[nginxPortCascadeDefaultNode]))

		t.Run("Node_SingleNodeDeployed_ExplicitWSRejectedThenHTTPDuplex", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-default-single",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeDefaultNode,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxWebSocketUpgradeRejected(t, ctx, fixture, true)
			assertNginxTransportUpgrade(t, ctx, fixture, string(handshake.TransportHTTPDuplex), handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 1536*1024, 4)
		})

		t.Run("Node_MultiNodeDeployed_AutoFallbackToHTTPDuplex", func(t *testing.T) {
			for _, profileID := range []string{"nnep-http-raw-v1", "nnep-json-api-v1"} {
				t.Run(profileID, func(t *testing.T) {
					fixture := suite.createSite(t, ctx, nginxSiteSpec{
						name:    "nginx-cascade-default-multi-" + profileID,
						runtime: "nodejs",
						profile: nginxBuiltinProfile(t, profileID),
						port:    nginxPortCascadeDefaultNode,
						deploy:  []string{"node-a", "node-b"},
					})
					assertNginxConnected(t, ctx, fixture, "nodejs")
					assertNginxSnapshotHostnameSpread(t, ctx, fixture)
					assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
					assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 256*1024, 4)

					down, err := fixture.env.svc.DowngradeSiteTransport(ctx, app.AdminActor(), fixture.siteID)
					if err != nil {
						t.Fatalf("DowngradeSiteTransport: %v", err)
					}
					if down.ActiveTransport != string(handshake.TransportUnaryHTTP) {
						t.Fatalf("transport after downgrade = %q, want %q", down.ActiveTransport, handshake.TransportUnaryHTTP)
					}
					assertNginxWebSocketUpgradeRejected(t, ctx, fixture, false)
				})
			}
		})
	})

	for _, tc := range []struct {
		name               string
		port               int
		rejectSubtest      string
		rejectSiteName     string
		rejectDeploy       []string
		rejectCheckSpread  bool
		rejectPayloadBytes int
		autoSiteName       string
	}{
		{
			name:               "OuterWS_InnerKeepaliveNoWS",
			port:               nginxPortCascadeOuterWSInnerKeepalive,
			rejectSubtest:      "Node_MultiNodeDeployed_ExplicitWSRejectedThenHTTPDuplex",
			rejectSiteName:     "nginx-cascade-keepalive-multi",
			rejectDeploy:       []string{"node-a", "node-b"},
			rejectCheckSpread:  true,
			rejectPayloadBytes: 256 * 1024,
			autoSiteName:       "nginx-cascade-keepalive-auto",
		},
		{
			name:               "OuterDefaultNoWS_InnerWS",
			port:               nginxPortCascadeOuterDefaultInnerWS,
			rejectSubtest:      "Node_SingleNodeDeployed_ExplicitWSRejectedThenHTTPDuplex",
			rejectSiteName:     "nginx-cascade-outer-default-ws-rejected",
			rejectDeploy:       []string{"node-a"},
			rejectCheckSpread:  false,
			rejectPayloadBytes: 128 * 1024,
			autoSiteName:       "nginx-cascade-outer-default-auto",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertNginxCascadedTopologyReachable(t, ctx, suite, tc.port, "node")
			assertNginxRawWebSocketUpgradeBlocked(t, ctx, net.JoinHostPort(suite.host, suite.ports[tc.port]))

			t.Run(tc.rejectSubtest, func(t *testing.T) {
				fixture := suite.createSite(t, ctx, nginxSiteSpec{
					name:    tc.rejectSiteName,
					runtime: "nodejs",
					profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
					port:    tc.port,
					deploy:  tc.rejectDeploy,
				})
				assertNginxConnected(t, ctx, fixture, "nodejs")
				if tc.rejectCheckSpread {
					assertNginxSnapshotHostnameSpread(t, ctx, fixture)
				}
				assertNginxWebSocketUpgradeRejected(t, ctx, fixture, true)
				assertNginxTransportUpgrade(t, ctx, fixture, string(handshake.TransportHTTPDuplex), handshake.TransportHTTPDuplex)
				assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, tc.rejectPayloadBytes, 4)
			})

			t.Run("Node_SingleNodeDeployed_AutoFallbackToHTTPDuplex", func(t *testing.T) {
				fixture := suite.createSite(t, ctx, nginxSiteSpec{
					name:    tc.autoSiteName,
					runtime: "nodejs",
					profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
					port:    tc.port,
					deploy:  []string{"node-a"},
				})
				assertNginxConnected(t, ctx, fixture, "nodejs")
				assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
				assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 128*1024, 4)
			})
		})
	}

	t.Run("PHPFPM_DefaultCascaded", func(t *testing.T) {
		assertNginxCascadedTopologyReachable(t, ctx, suite, nginxPortCascadeDefaultPHP, "php")

		t.Run("SingleNodeDeployed", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-php-single",
				runtime: "php",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeDefaultPHP,
				deploy:  []string{"php-a"},
			})
			assertNginxPHPFixture(t, ctx, fixture)
		})

		t.Run("MultiNodeDeployed", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-php-multi",
				runtime: "php",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeDefaultPHP,
				deploy:  []string{"php-a", "php-b"},
			})
			assertNginxConnected(t, ctx, fixture, "php")
			assertNginxSnapshotHostnameSpread(t, ctx, fixture)
			assertNginxRepeatedConnectivity(t, ctx, fixture, "php", 6)
			assertNginxPHPStreamlessFallback(t, ctx, fixture)
			assertNginxPluginSuite(t, ctx, fixture, "php")
		})
	})
}
