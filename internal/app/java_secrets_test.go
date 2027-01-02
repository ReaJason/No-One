package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/javaclass"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type lockedStderrBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedStderrBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedStderrBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func setupM4CompiledLayerOverrides(t *testing.T, jdk8Home string) map[string][]byte {
	t.Helper()
	if jdk8Home == "" {
		t.Skip("JDK 8 javac (-source 1.5 -target 1.5) required for M4 plugin compilation")
	}
	if _, err := assets.ResolveCodeExecLayer(assets.PluginIDJavaCodeExecSecrets); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected error resolving %s: %v", assets.PluginIDJavaCodeExecSecrets, err)
	}
	compiled := map[string][]byte{
		assets.PluginIDJavaCodeExecHost:          compilePluginJava15ToTemp(t, jdk8Home, "runtimes/plugins/java_code_exec/java/JavaCodeExecHostPlugin.java", assets.JavaCodeExecMaxClassBytes),
		assets.PluginIDJavaCodeExecSnippetRunner: compilePluginJava15ToTemp(t, jdk8Home, "runtimes/plugins/java_code_exec/java/JavaCodeExecRunnerPlugin.java", assets.JavaCodeExecMaxClassBytes),
		assets.PluginIDJavaCodeExecSecrets:       compilePluginJava15ToTemp(t, jdk8Home, "runtimes/plugins/java_code_exec/java/JavaCodeExecSecretsPlugin.java", assets.JavaCodeExecMaxClassBytes),
	}
	prev := resolveCodeExecLayerOverride
	resolveCodeExecLayerOverride = func(layerID string) ([]byte, error) {
		if b, ok := compiled[layerID]; ok {
			return append([]byte(nil), b...), nil
		}
		return nil, nil
	}
	t.Cleanup(func() {
		resolveCodeExecLayerOverride = prev
	})
	return compiled
}

type localRESP2Server struct {
	addr     string
	port     int
	password string
	mu       sync.Mutex
	kv       map[string]string
	hashes   map[string]map[string]string
	ln       net.Listener
}

func startLocalRESP2Server(t *testing.T, password string) *localRESP2Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen RESP2: %v", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("expected *net.TCPAddr, got %T", ln.Addr())
	}
	srv := &localRESP2Server{
		addr:     ln.Addr().String(),
		port:     tcpAddr.Port,
		password: password,
		kv: map[string]string{
			"app:secret:token": "initial-secret-val",
			"app:db:pass":      "plain-redis-stored-pass",
		},
		hashes: map[string]map[string]string{
			"user:admin": {"role": "superadmin", "api_key": "ak-hash-plain-123"},
		},
		ln: ln,
	}
	t.Cleanup(func() { _ = ln.Close() })
	go srv.acceptLoop()
	return srv
}

func (s *localRESP2Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.serveConn(conn)
	}
}

func (s *localRESP2Server) serveConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	authed := s.password == ""
	selectedDB := 0
	for {
		args, err := readRESP2Array(r)
		if err != nil || len(args) == 0 {
			return
		}
		cmd := strings.ToUpper(args[0])
		if cmd == "AUTH" {
			ok := false
			if len(args) == 2 && args[1] == s.password {
				ok = true
			} else if len(args) == 3 && args[2] == s.password {
				ok = true
			}
			if ok {
				authed = true
				_, _ = io.WriteString(conn, "+OK\r\n")
			} else {
				_, _ = io.WriteString(conn, "-WRONGPASS invalid username-password pair\r\n")
			}
			continue
		}
		if !authed {
			_, _ = io.WriteString(conn, "-NOAUTH Authentication required.\r\n")
			continue
		}
		switch cmd {
		case "SELECT":
			if len(args) >= 2 {
				selectedDB, _ = strconv.Atoi(args[1])
			}
			_, _ = io.WriteString(conn, "+OK\r\n")
		case "PING":
			if len(args) >= 2 {
				_, _ = io.WriteString(conn, resp2Bulk(args[1]))
			} else {
				_, _ = io.WriteString(conn, "+PONG\r\n")
			}
		case "INFO":
			info := fmt.Sprintf("# Server\r\nredis_version:7.2.4\r\ntcp_port:%d\r\nselected_db:%d\r\n", s.port, selectedDB)
			_, _ = io.WriteString(conn, resp2Bulk(info))
		case "DBSIZE":
			s.mu.Lock()
			n := len(s.kv) + len(s.hashes)
			s.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", n)
		case "GET":
			if len(args) < 2 {
				_, _ = io.WriteString(conn, "-ERR wrong number of arguments for 'get' command\r\n")
				continue
			}
			s.mu.Lock()
			v, ok := s.kv[args[1]]
			s.mu.Unlock()
			if !ok {
				_, _ = io.WriteString(conn, "$-1\r\n")
			} else {
				_, _ = io.WriteString(conn, resp2Bulk(v))
			}
		case "MGET":
			s.mu.Lock()
			var out strings.Builder
			fmt.Fprintf(&out, "*%d\r\n", len(args)-1)
			for _, k := range args[1:] {
				if v, ok := s.kv[k]; ok {
					out.WriteString(resp2Bulk(v))
				} else {
					out.WriteString("$-1\r\n")
				}
			}
			s.mu.Unlock()
			_, _ = io.WriteString(conn, out.String())
		case "SET":
			if len(args) < 3 {
				_, _ = io.WriteString(conn, "-ERR wrong number of arguments for 'set' command\r\n")
				continue
			}
			s.mu.Lock()
			s.kv[args[1]] = args[2]
			s.mu.Unlock()
			_, _ = io.WriteString(conn, "+OK\r\n")
		case "DEL":
			deleted := 0
			s.mu.Lock()
			for _, k := range args[1:] {
				if _, ok := s.kv[k]; ok {
					delete(s.kv, k)
					deleted++
				}
			}
			s.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", deleted)
		case "SCAN", "KEYS":
			s.mu.Lock()
			keys := make([]string, 0, len(s.kv)+len(s.hashes))
			for k := range s.kv {
				keys = append(keys, k)
			}
			for k := range s.hashes {
				keys = append(keys, k)
			}
			s.mu.Unlock()
			if cmd == "KEYS" {
				var out strings.Builder
				fmt.Fprintf(&out, "*%d\r\n", len(keys))
				for _, k := range keys {
					out.WriteString(resp2Bulk(k))
				}
				_, _ = io.WriteString(conn, out.String())
			} else {
				var out strings.Builder
				out.WriteString("*2\r\n$1\r\n0\r\n")
				fmt.Fprintf(&out, "*%d\r\n", len(keys))
				for _, k := range keys {
					out.WriteString(resp2Bulk(k))
				}
				_, _ = io.WriteString(conn, out.String())
			}
		case "HGETALL":
			if len(args) < 2 {
				_, _ = io.WriteString(conn, "*0\r\n")
				continue
			}
			s.mu.Lock()
			hm := s.hashes[args[1]]
			var out strings.Builder
			fmt.Fprintf(&out, "*%d\r\n", len(hm)*2)
			for k, v := range hm {
				out.WriteString(resp2Bulk(k))
				out.WriteString(resp2Bulk(v))
			}
			s.mu.Unlock()
			_, _ = io.WriteString(conn, out.String())
		case "CLIENT":
			if len(args) >= 2 && strings.EqualFold(args[1], "LIST") {
				_, _ = io.WriteString(conn, resp2Bulk("id=1 addr=127.0.0.1:45001 fd=8 name=noone-test db=0\n"))
			} else {
				_, _ = io.WriteString(conn, "-ERR unsupported CLIENT subcommand\r\n")
			}
		case "CONFIG":
			if len(args) >= 3 && strings.EqualFold(args[1], "GET") {
				var out strings.Builder
				out.WriteString("*2\r\n")
				out.WriteString(resp2Bulk(args[2]))
				out.WriteString(resp2Bulk("268435456"))
				_, _ = io.WriteString(conn, out.String())
			} else {
				_, _ = io.WriteString(conn, "-ERR unsupported CONFIG subcommand\r\n")
			}
		default:
			_, _ = io.WriteString(conn, "-ERR unknown command '"+cmd+"'\r\n")
		}
	}
}

func resp2Bulk(s string) string {
	return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
}

func readRESP2Array(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("expected array, got %q", line)
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, fmt.Errorf("invalid array length %q", line)
	}
	out := make([]string, 0, n)
	for range n {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if !strings.HasPrefix(hdr, "$") {
			return nil, fmt.Errorf("expected bulk header, got %q", hdr)
		}
		sz, err := strconv.Atoi(hdr[1:])
		if err != nil || sz < 0 {
			return nil, fmt.Errorf("invalid bulk size %q", hdr)
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:sz]))
	}
	return out, nil
}

func startSecretsTestJVM(t *testing.T, javaHome string, psk []byte, redisPort int, redisPass string) string {
	t.Helper()
	javacBin := filepath.Join(javaHome, "bin", "javac")
	javaBin := filepath.Join(javaHome, "bin", "java")
	root := repoRootDir(t)
	connClass := filepath.Join(root, "internal", "assets", "dist", "NoOneConnector.class")
	tmpDir := t.TempDir()

	fixtureSrc := `
package fixtures;

import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.PrivateKey;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;
import javax.crypto.SecretKey;
import javax.crypto.spec.SecretKeySpec;

public class SecretsFixtures {
    public static void bootstrap(int redisPort, String redisPass) throws Exception {
        // Spring Environment + PropertySources (including Spring built-in systemProperties & systemEnvironment)
        System.setProperty("non.secret.sys.prop", "sys-prop-noise-val");
        org.springframework.core.env.MutablePropertySources pss = new org.springframework.core.env.MutablePropertySources();
        Map<String, Object> sysProps = new LinkedHashMap<String, Object>();
        sysProps.put("non.secret.sys.prop", "sys-prop-noise-val");
        sysProps.put("java.vendor.url.bug", "http://bugreport.sun.com/bugreport/");
        pss.addLast(new org.springframework.core.env.OriginTrackedMapPropertySource("systemProperties", sysProps));

        Map<String, Object> sysEnv = new LinkedHashMap<String, Object>();
        sysEnv.put("NON_SECRET_PROC_ENV", "proc-env-noise-val");
        pss.addLast(new org.springframework.core.env.OriginTrackedMapPropertySource("systemEnvironment", sysEnv));

        Map<String, Object> appProps = new LinkedHashMap<String, Object>();
        appProps.put("app.master.key", new org.springframework.boot.origin.OriginTrackedValue("plain-master-secret-999"));
        appProps.put("spring.data.redis.host", "127.0.0.1");
        appProps.put("spring.data.redis.port", String.valueOf(redisPort));
        appProps.put("spring.data.redis.password", redisPass);
        appProps.put("spring.data.redis.database", "2");
        appProps.put("jwt.hmac.secret", "env-jwt-hmac-plain-key");
        appProps.put("spring.security.oauth2.client.registration.github.client-secret", "gh-oauth-secret-plain");
        pss.addLast(new org.springframework.core.env.OriginTrackedMapPropertySource("applicationConfig: [classpath:/application.yml]", appProps));

        Map<String, Object> consulProps = new LinkedHashMap<String, Object>();
        consulProps.put("consul.service.token", "consul-kv-secret-plain");
        pss.addLast(new org.springframework.cloud.consul.config.ConsulPropertySource("consul:config/app/", consulProps));

        org.springframework.core.env.StandardEnvironment env = new org.springframework.core.env.StandardEnvironment(pss);
        org.springframework.beans.factory.support.DefaultListableBeanFactory bf = new org.springframework.beans.factory.support.DefaultListableBeanFactory();

        // Nacos
        com.alibaba.nacos.client.config.impl.CacheData cd = new com.alibaba.nacos.client.config.impl.CacheData(
            "app-prod.yaml", "DEFAULT_GROUP", "prod-ns", "nacos.db.password=NacosPlainSecret!1\njwt.key=nacos-jwt-plain", "md5-1");
        com.alibaba.nacos.client.config.impl.ClientWorker worker = new com.alibaba.nacos.client.config.impl.ClientWorker(cd);
        bf.registerSingleton("nacosConfigService", new com.alibaba.nacos.client.config.NacosConfigService(
            worker, "127.0.0.1:8848", "prod-ns", "nacos-user", "nacos-pass-plain", "nacos-ak-plain", "nacos-sk-plain"));

        // Apollo
        Properties apolloProps = new Properties();
        apolloProps.setProperty("apollo.api.token", "ApolloPlainToken#2");
        bf.registerSingleton("apolloDefaultConfig", new com.ctrip.framework.apollo.internals.DefaultConfig("demo-app", "default", "application", apolloProps));

        // Spring Cloud Config & Consul properties
        bf.registerSingleton("configClientProperties", new org.springframework.cloud.config.client.ConfigClientProperties(
            "http://cfg.internal:8888", "cfguser", "cfgpass-plain", "cfg-bearer-plain", "demo-app", "prod", "main"));
        bf.registerSingleton("consulConfigProperties", new org.springframework.cloud.consul.config.ConsulProperties(
            "127.0.0.1", 8500, "consul-acl-token-plain", "dc1"));

        // Sa-Token
        cn.dev33.satoken.config.SaTokenConfig saCfg = new cn.dev33.satoken.config.SaTokenConfig("Authorization", "sa-token-jwt-secret-plain", "jwt-style");
        cn.dev33.satoken.SaManager.setConfig(saCfg);
        bf.registerSingleton("saTokenConfig", saCfg);

        // JJWT SecretKeySpec + RSA PrivateKey + OAuth2 ClientRegistration
        SecretKey hmacKey = new SecretKeySpec("hmac-sha256-plain-secret-key-0123456789".getBytes("UTF-8"), "HmacSHA256");
        KeyPairGenerator kpg = KeyPairGenerator.getInstance("RSA");
        kpg.initialize(1024);
        KeyPair kp = kpg.generateKeyPair();
        bf.registerSingleton("jwtHelper", new io.jsonwebtoken.impl.DefaultJwtParser(hmacKey, kp.getPrivate()));
        bf.registerSingleton("oauth2Repo", new org.springframework.security.oauth2.client.registration.InMemoryClientRegistrationRepository(
            "corp-sso", "corp-client-id", "oauth2-client-secret-plain"));

        // Tomcat / Shiro / Spring Session
        org.apache.catalina.session.StandardManager tomcatMgr = new org.apache.catalina.session.StandardManager();
        tomcatMgr.addSession("TOMCAT_SESS_001", "alice", "role", "admin");
        bf.registerSingleton("tomcatManager", tomcatMgr);

        org.apache.shiro.session.mgt.eis.MemorySessionDAO shiroDao = new org.apache.shiro.session.mgt.eis.MemorySessionDAO();
        shiroDao.addSession("SHIRO_SESS_002", "10.0.0.5", "bob");
        bf.registerSingleton("shiroSessionDAO", shiroDao);

        org.springframework.session.MapSessionRepository springSessRepo = new org.springframework.session.MapSessionRepository();
        springSessRepo.addSession("SPRING_SESS_003", "tenant", "sec-lab");
        bf.registerSingleton("springSessionRepository", springSessRepo);

        // Cloud AK/SK SDK objects (Aliyun, AWS, Tencent, Huawei, MinIO)
        bf.registerSingleton("aliyunOss", new com.aliyun.oss.OSSClient("LTAI5tAliyunKey", "AliyunSecretPlain", "AliyunStsPlain", "https://oss-cn-hangzhou.aliyuncs.com"));
        bf.registerSingleton("awsCreds", new com.amazonaws.auth.BasicSessionCredentials("AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "FwoGZXIvYXdzSTS"));
        bf.registerSingleton("tencentCreds", new com.tencentcloudapi.common.Credential("AKIDTencentSecretId", "TencentSecretKeyPlain", "TencentTokenPlain"));
        bf.registerSingleton("huaweiCreds", new com.huaweicloud.sdk.core.auth.BasicCredentials("HUAWEIAKPLAIN", "HUAWEISKPLAIN", "HUAWEISTSPLAIN"));
        bf.registerSingleton("minioClient", new io.minio.MinioClient("minioAdminKey", "minioAdminSecretPlain", "http://127.0.0.1:9000"));

        // Live Redis clients wired to real local TCP RESP2 test server
        org.springframework.data.redis.connection.lettuce.LettuceConnectionFactory lettuceFactory =
            new org.springframework.data.redis.connection.lettuce.LettuceConnectionFactory("127.0.0.1", redisPort, 2, redisPass);
        bf.registerSingleton("redisTemplate", new org.springframework.data.redis.core.StringRedisTemplate(lettuceFactory));
        bf.registerSingleton("jedisPool", new redis.clients.jedis.JedisPool("127.0.0.1", redisPort, 0, redisPass));
        bf.registerSingleton("redissonClient", new org.redisson.Redisson(new org.redisson.config.Config("redis://127.0.0.1:" + redisPort + "/1", redisPass)));

        org.springframework.boot.web.servlet.context.AnnotationConfigServletWebServerApplicationContext appCtx =
            new org.springframework.boot.web.servlet.context.AnnotationConfigServletWebServerApplicationContext("embedded-demo", env, bf);
        org.springframework.boot.SpringApplicationShutdownHook hook = new org.springframework.boot.SpringApplicationShutdownHook(appCtx);
        Runtime.getRuntime().addShutdownHook(hook);
    }
}
`

	// Supporting minimal package classes matching Spring/Nacos/Apollo/Sa-Token/Tomcat/Shiro/Cloud/Redis shapes
	extraFiles := map[string]string{
		"org/springframework/boot/origin/OriginTrackedValue.java": `package org.springframework.boot.origin;
public class OriginTrackedValue {
    private final Object value;
    public OriginTrackedValue(Object value) { this.value = value; }
    public Object getValue() { return value; }
    public String toString() { return String.valueOf(value); }
}`,
		"org/springframework/core/env/PropertySource.java": `package org.springframework.core.env;
public abstract class PropertySource<T> {
    protected final String name;
    protected final T source;
    public PropertySource(String name, T source) { this.name = name; this.source = source; }
    public String getName() { return name; }
    public T getSource() { return source; }
    public abstract Object getProperty(String name);
}`,
		"org/springframework/core/env/OriginTrackedMapPropertySource.java": `package org.springframework.core.env;
import java.util.Map;
public class OriginTrackedMapPropertySource extends PropertySource<Map<String, Object>> {
    public OriginTrackedMapPropertySource(String name, Map<String, Object> source) { super(name, source); }
    public String[] getPropertyNames() { return source.keySet().toArray(new String[0]); }
    public Object getProperty(String key) { return source.get(key); }
}`,
		"org/springframework/cloud/consul/config/ConsulPropertySource.java": `package org.springframework.cloud.consul.config;
import java.util.Map;
public class ConsulPropertySource extends org.springframework.core.env.PropertySource<Map<String, Object>> {
    public ConsulPropertySource(String name, Map<String, Object> source) { super(name, source); }
    public String[] getPropertyNames() { return source.keySet().toArray(new String[0]); }
    public Object getProperty(String key) { return source.get(key); }
}`,
		"org/springframework/core/env/MutablePropertySources.java": `package org.springframework.core.env;
import java.util.*;
public class MutablePropertySources implements Iterable<PropertySource<?>> {
    private final List<PropertySource<?>> list = new ArrayList<PropertySource<?>>();
    public void addLast(PropertySource<?> ps) { list.add(ps); }
    public Iterator<PropertySource<?>> iterator() { return list.iterator(); }
}`,
		"org/springframework/core/env/StandardEnvironment.java": `package org.springframework.core.env;
public class StandardEnvironment {
    private final MutablePropertySources pss;
    public StandardEnvironment(MutablePropertySources pss) { this.pss = pss; }
    public MutablePropertySources getPropertySources() { return pss; }
    public String getProperty(String key) {
        for (PropertySource<?> ps : pss) {
            Object v = ps.getProperty(key);
            if (v != null) return String.valueOf(v);
        }
        return null;
    }
}`,
		"org/springframework/beans/factory/support/DefaultListableBeanFactory.java": `package org.springframework.beans.factory.support;
import java.util.*;
public class DefaultListableBeanFactory {
    private final Map<String, Object> singletonObjects = new LinkedHashMap<String, Object>();
    public void registerSingleton(String name, Object bean) { singletonObjects.put(name, bean); }
}`,
		"org/springframework/boot/web/servlet/context/AnnotationConfigServletWebServerApplicationContext.java": `package org.springframework.boot.web.servlet.context;
public class AnnotationConfigServletWebServerApplicationContext {
    private final String id;
    private final Object environment;
    private final Object beanFactory;
    public AnnotationConfigServletWebServerApplicationContext(String id, Object env, Object bf) {
        this.id = id; this.environment = env; this.beanFactory = bf;
    }
    public String getId() { return id; }
    public Object getEnvironment() { return environment; }
    public Object getBeanFactory() { return beanFactory; }
}`,
		"org/springframework/boot/SpringApplicationShutdownHook.java": `package org.springframework.boot;
import java.util.*;
public class SpringApplicationShutdownHook extends Thread {
    private final Set<Object> contexts = new LinkedHashSet<Object>();
    private final Set<Object> closedContexts = new LinkedHashSet<Object>();
    public SpringApplicationShutdownHook(Object ctx) { contexts.add(ctx); }
    public void run() {}
}`,
		"com/alibaba/nacos/client/config/impl/CacheData.java": `package com.alibaba.nacos.client.config.impl;
public class CacheData {
    public String dataId; public String group; public String tenant; public String content; public String md5;
    public CacheData(String dataId, String group, String tenant, String content, String md5) {
        this.dataId = dataId; this.group = group; this.tenant = tenant; this.content = content; this.md5 = md5;
    }
}`,
		"com/alibaba/nacos/client/config/impl/ClientWorker.java": `package com.alibaba.nacos.client.config.impl;
import java.util.*;
import java.util.concurrent.atomic.AtomicReference;
public class ClientWorker {
    private final AtomicReference<Map<String, CacheData>> cacheMap = new AtomicReference<Map<String, CacheData>>();
    public ClientWorker(CacheData cd) {
        Map<String, CacheData> m = new LinkedHashMap<String, CacheData>();
        m.put(cd.dataId, cd);
        cacheMap.set(m);
    }
}`,
		"com/alibaba/nacos/client/config/NacosConfigService.java": `package com.alibaba.nacos.client.config;
import com.alibaba.nacos.client.config.impl.ClientWorker;
public class NacosConfigService {
    private final ClientWorker worker;
    private final String serverAddr, namespace, username, password, accessKey, secretKey;
    public NacosConfigService(ClientWorker worker, String sa, String ns, String u, String p, String ak, String sk) {
        this.worker = worker; this.serverAddr = sa; this.namespace = ns;
        this.username = u; this.password = p; this.accessKey = ak; this.secretKey = sk;
    }
}`,
		"com/ctrip/framework/apollo/internals/DefaultConfig.java": `package com.ctrip.framework.apollo.internals;
import java.util.Properties;
import java.util.concurrent.atomic.AtomicReference;
public class DefaultConfig {
    private final String m_appId, m_cluster, m_namespace;
    private final AtomicReference<Properties> m_configProperties = new AtomicReference<Properties>();
    public DefaultConfig(String appId, String cluster, String ns, Properties props) {
        this.m_appId = appId; this.m_cluster = cluster; this.m_namespace = ns;
        this.m_configProperties.set(props);
    }
}`,
		"org/springframework/cloud/config/client/ConfigClientProperties.java": `package org.springframework.cloud.config.client;
public class ConfigClientProperties {
    private String uri, username, password, token, name, profile, label;
    public ConfigClientProperties(String uri, String u, String p, String t, String n, String prof, String lbl) {
        this.uri = uri; this.username = u; this.password = p; this.token = t; this.name = n; this.profile = prof; this.label = lbl;
    }
}`,
		"org/springframework/cloud/consul/config/ConsulProperties.java": `package org.springframework.cloud.consul.config;
public class ConsulProperties {
    private String host; private int port; private String aclToken; private String datacenter;
    public ConsulProperties(String h, int p, String tok, String dc) {
        this.host = h; this.port = p; this.aclToken = tok; this.datacenter = dc;
    }
}`,
		"cn/dev33/satoken/config/SaTokenConfig.java": `package cn.dev33.satoken.config;
public class SaTokenConfig {
    private String tokenName, jwtSecretKey, tokenStyle;
    public SaTokenConfig(String tn, String jsk, String ts) { this.tokenName = tn; this.jwtSecretKey = jsk; this.tokenStyle = ts; }
    public String getTokenName() { return tokenName; }
    public String getJwtSecretKey() { return jwtSecretKey; }
    public String getTokenStyle() { return tokenStyle; }
}`,
		"cn/dev33/satoken/SaManager.java": `package cn.dev33.satoken;
import cn.dev33.satoken.config.SaTokenConfig;
public class SaManager {
    private static SaTokenConfig config;
    public static void setConfig(SaTokenConfig c) { config = c; }
    public static SaTokenConfig getConfig() { return config; }
}`,
		"io/jsonwebtoken/impl/DefaultJwtParser.java": `package io.jsonwebtoken.impl;
import java.security.PrivateKey;
import javax.crypto.SecretKey;
public class DefaultJwtParser {
    private final SecretKey key;
    private final PrivateKey signingKey;
    public DefaultJwtParser(SecretKey key, PrivateKey pk) { this.key = key; this.signingKey = pk; }
}`,
		"org/springframework/security/oauth2/client/registration/InMemoryClientRegistrationRepository.java": `package org.springframework.security.oauth2.client.registration;
import java.util.*;
public class InMemoryClientRegistrationRepository {
    public static class Reg {
        private final String registrationId, clientId, clientSecret;
        public Reg(String r, String id, String sec) { this.registrationId = r; this.clientId = id; this.clientSecret = sec; }
        public String getRegistrationId() { return registrationId; }
        public String getClientId() { return clientId; }
        public String getClientSecret() { return clientSecret; }
    }
    private final Map<String, Reg> registrations = new LinkedHashMap<String, Reg>();
    public InMemoryClientRegistrationRepository(String r, String id, String sec) { registrations.put(r, new Reg(r, id, sec)); }
}`,
		"org/apache/catalina/session/StandardManager.java": `package org.apache.catalina.session;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;
public class StandardManager {
    public static class StandardSession {
        private final String id;
        private final String principal;
        private final Map<String, Object> attributes = new ConcurrentHashMap<String, Object>();
        public StandardSession(String id, String p, String k, Object v) {
            this.id = id; this.principal = p; attributes.put(k, v);
        }
        public String getIdInternal() { return id; }
        public boolean isValid() { return true; }
        public Object getPrincipal() { return principal; }
        public long getCreationTime() { return 1700000000000L; }
        public long getLastAccessedTime() { return 1700000010000L; }
    }
    protected final Map<String, Object> sessions = new ConcurrentHashMap<String, Object>();
    public void addSession(String id, String p, String k, Object v) { sessions.put(id, new StandardSession(id, p, k, v)); }
}`,
		"org/apache/shiro/session/mgt/eis/SessionDAO.java": `package org.apache.shiro.session.mgt.eis;
import java.util.Collection;
public interface SessionDAO { Collection<Object> getActiveSessions(); }`,
		"org/apache/shiro/session/mgt/eis/MemorySessionDAO.java": `package org.apache.shiro.session.mgt.eis;
import java.util.*;
public class MemorySessionDAO implements SessionDAO {
    public static class SimpleSession {
        private final String id, host;
        private final Map<Object, Object> attrs = new LinkedHashMap<Object, Object>();
        public SimpleSession(String id, String host, String user) {
            this.id = id; this.host = host;
            attrs.put("org.apache.shiro.subject.support.DefaultSubjectContext_PRINCIPALS_SESSION_KEY", user);
        }
        public String getId() { return id; }
        public String getHost() { return host; }
        public Collection<Object> getAttributeKeys() { return attrs.keySet(); }
        public Object getAttribute(Object k) { return attrs.get(k); }
    }
    private final List<Object> active = new ArrayList<Object>();
    public void addSession(String id, String host, String user) { active.add(new SimpleSession(id, host, user)); }
    public Collection<Object> getActiveSessions() { return active; }
}`,
		"org/springframework/session/SessionRepository.java": `package org.springframework.session;
public interface SessionRepository {}`,
		"org/springframework/session/MapSessionRepository.java": `package org.springframework.session;
import java.util.*;
public class MapSessionRepository implements SessionRepository {
    public static class MapSession {
        private final String id;
        private final Map<String, Object> attrs = new LinkedHashMap<String, Object>();
        public MapSession(String id, String k, Object v) { this.id = id; attrs.put(k, v); }
        public String getId() { return id; }
        public Set<String> getAttributeNames() { return attrs.keySet(); }
        public Object getAttribute(String k) { return attrs.get(k); }
    }
    private final Map<String, Object> sessions = new LinkedHashMap<String, Object>();
    public void addSession(String id, String k, Object v) { sessions.put(id, new MapSession(id, k, v)); }
}`,
		"com/aliyun/oss/OSSClient.java": `package com.aliyun.oss;
public class OSSClient {
    private final String accessKeyId, secretAccessKey, securityToken, endpoint;
    public OSSClient(String ak, String sk, String sts, String ep) {
        this.accessKeyId = ak; this.secretAccessKey = sk; this.securityToken = sts; this.endpoint = ep;
    }
    public String getAccessKeyId() { return accessKeyId; }
    public String getSecretAccessKey() { return secretAccessKey; }
    public String getSecurityToken() { return securityToken; }
    public String getEndpoint() { return endpoint; }
}`,
		"com/amazonaws/auth/BasicSessionCredentials.java": `package com.amazonaws.auth;
public class BasicSessionCredentials {
    private final String ak, sk, tok;
    public BasicSessionCredentials(String ak, String sk, String tok) { this.ak = ak; this.sk = sk; this.tok = tok; }
    public String getAWSAccessKeyId() { return ak; }
    public String getAWSSecretKey() { return sk; }
    public String getSessionToken() { return tok; }
}`,
		"com/tencentcloudapi/common/Credential.java": `package com.tencentcloudapi.common;
public class Credential {
    private final String secretId, secretKey, token;
    public Credential(String id, String sk, String tok) { this.secretId = id; this.secretKey = sk; this.token = tok; }
    public String getSecretId() { return secretId; }
    public String getSecretKey() { return secretKey; }
    public String getToken() { return token; }
}`,
		"com/huaweicloud/sdk/core/auth/BasicCredentials.java": `package com.huaweicloud.sdk.core.auth;
public class BasicCredentials {
    private final String ak, sk, securityToken;
    public BasicCredentials(String ak, String sk, String tok) { this.ak = ak; this.sk = sk; this.securityToken = tok; }
    public String getAk() { return ak; }
    public String getSk() { return sk; }
    public String getSecurityToken() { return securityToken; }
}`,
		"io/minio/MinioClient.java": `package io.minio;
public class MinioClient {
    private final String accessKey, secretKey, baseUrl;
    public MinioClient(String ak, String sk, String url) { this.accessKey = ak; this.secretKey = sk; this.baseUrl = url; }
    public String accessKey() { return accessKey; }
    public String secretKey() { return secretKey; }
}`,
		"org/springframework/data/redis/connection/RedisConnectionFactory.java": `package org.springframework.data.redis.connection;
public interface RedisConnectionFactory { Object getConnection(); }`,
		"org/springframework/data/redis/connection/lettuce/LettuceConnectionFactory.java": `package org.springframework.data.redis.connection.lettuce;
import java.io.*;
import java.net.*;
import java.util.*;
import org.springframework.data.redis.connection.RedisConnectionFactory;
public class LettuceConnectionFactory implements RedisConnectionFactory {
    private final String hostName;
    private final int port;
    private final int database;
    private final String password;
    public LettuceConnectionFactory(String h, int p, int db, String pw) {
        this.hostName = h; this.port = p; this.database = db; this.password = pw;
    }
    public String getHostName() { return hostName; }
    public int getPort() { return port; }
    public int getDatabase() { return database; }
    public String getPassword() { return password; }
    public Object getConnection() { return new Conn(hostName, port, database, password); }

    public static class Conn {
        private final String h; private final int p, db; private final String pw;
        private Socket sock;
        public Conn(String h, int p, int db, String pw) { this.h = h; this.p = p; this.db = db; this.pw = pw; }
        public Object execute(String cmd, byte[]... args) throws Exception {
            sock = new Socket();
            sock.connect(new InetSocketAddress(h, p), 3000);
            sock.setSoTimeout(3000);
            OutputStream os = sock.getOutputStream();
            BufferedInputStream bis = new BufferedInputStream(sock.getInputStream());
            if (pw != null && pw.length() > 0) {
                send(os, "AUTH", new byte[][]{pw.getBytes("UTF-8")});
                readResp(bis);
            }
            if (db > 0) {
                send(os, "SELECT", new byte[][]{String.valueOf(db).getBytes("UTF-8")});
                readResp(bis);
            }
            send(os, cmd, args);
            return readResp(bis);
        }
        public void close() { if (sock != null) { try { sock.close(); } catch (Throwable ignored) {} } }
        private static void send(OutputStream os, String cmd, byte[][] args) throws IOException {
            int n = 1 + (args != null ? args.length : 0);
            os.write(("*" + n + "\r\n").getBytes("UTF-8"));
            byte[] cb = cmd.getBytes("UTF-8");
            os.write(("$" + cb.length + "\r\n").getBytes("UTF-8")); os.write(cb); os.write("\r\n".getBytes("UTF-8"));
            if (args != null) {
                for (int i = 0; i < args.length; i++) {
                    os.write(("$" + args[i].length + "\r\n").getBytes("UTF-8")); os.write(args[i]); os.write("\r\n".getBytes("UTF-8"));
                }
            }
            os.flush();
        }
        private static Object readResp(InputStream is) throws IOException {
            int p = is.read();
            ByteArrayOutputStream lb = new ByteArrayOutputStream();
            int prev = -1, b;
            while ((b = is.read()) != -1) {
                if (prev == '\r' && b == '\n') break;
                lb.write(b); prev = b;
            }
            byte[] larr = lb.toByteArray();
            String line = new String(larr, 0, Math.max(0, larr.length - 1), "UTF-8");
            if (p == '+') return line;
            if (p == ':') return Long.valueOf(line);
            if (p == '-') throw new RuntimeException(line);
            if (p == '$') {
                int len = Integer.parseInt(line);
                if (len < 0) return null;
                byte[] d = new byte[len];
                int off = 0;
                while (off < len) off += is.read(d, off, len - off);
                is.read(); is.read();
                return d;
            }
            if (p == '*') {
                int cnt = Integer.parseInt(line);
                List<Object> out = new ArrayList<Object>(cnt);
                for (int i = 0; i < cnt; i++) out.add(readResp(is));
                return out;
            }
            return null;
        }
    }
}`,
		"org/springframework/data/redis/core/StringRedisTemplate.java": `package org.springframework.data.redis.core;
import org.springframework.data.redis.connection.RedisConnectionFactory;
public class StringRedisTemplate {
    private final RedisConnectionFactory connectionFactory;
    public StringRedisTemplate(RedisConnectionFactory cf) { this.connectionFactory = cf; }
    public RedisConnectionFactory getConnectionFactory() { return connectionFactory; }
}`,
		"redis/clients/jedis/JedisPool.java": `package redis.clients.jedis;
public class JedisPool {
    public static class Factory {
        private final String host; private final int port; private final int database; private final String password;
        public Factory(String h, int p, int db, String pw) { this.host = h; this.port = p; this.database = db; this.password = pw; }
    }
    private final Factory factory;
    public JedisPool(String h, int p, int db, String pw) { this.factory = new Factory(h, p, db, pw); }
    public Object getResource() { return null; }
}`,
		"org/redisson/config/Config.java": `package org.redisson.config;
public class Config {
    public static class SingleServerConfig {
        private final String address, password; private final int database;
        public SingleServerConfig(String a, String p, int db) { this.address = a; this.password = p; this.database = db; }
        public String getAddress() { return address; }
        public String getPassword() { return password; }
        public int getDatabase() { return database; }
    }
    private final SingleServerConfig singleServerConfig;
    public Config(String addr, String pw) { this.singleServerConfig = new SingleServerConfig(addr, pw, 1); }
}`,
		"org/redisson/Redisson.java": `package org.redisson;
import org.redisson.config.Config;
public class Redisson {
    private final Config config;
    public Redisson(Config config) { this.config = config; }
    public Config getConfig() { return config; }
}`,
	}

	var srcFiles []string
	writeSrc := func(rel, code string) {
		full := filepath.Join(tmpDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(code), 0o600); err != nil {
			t.Fatal(err)
		}
		srcFiles = append(srcFiles, full)
	}
	for rel, code := range extraFiles {
		writeSrc(rel, code)
	}
	writeSrc("fixtures/SecretsFixtures.java", fixtureSrc)

	harnessSrc := `
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.*;
import java.lang.reflect.Constructor;
import java.net.InetSocketAddress;

public class SecretsTestServer extends ClassLoader {
    private static byte[] readFile(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }
    private static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        return out.toByteArray();
    }
    private static byte[] hexDecode(String hex) {
        byte[] out = new byte[hex.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }
    private Class loadConn(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }
    public static void main(String[] args) throws Exception {
        int redisPort = Integer.parseInt(args[2]);
        String redisPass = args[3];
        fixtures.SecretsFixtures.bootstrap(redisPort, redisPass);

        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        Class cls = new SecretsTestServer().loadConn(connBytes);
        Constructor ctor = cls.getConstructor(new Class[]{byte[].class});
        final Object connector = ctor.newInstance(new Object[]{psk});

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/nnep", new HttpHandler() {
            public void handle(HttpExchange ex) throws IOException {
                byte[] req = readAll(ex.getRequestBody());
                byte[][] holder = new byte[1][];
                int now = (int) (System.currentTimeMillis() / 1000L);
                boolean ok = connector.equals(new Object[]{"frame", req, holder, Integer.valueOf(now)});
                byte[] resp = holder[0];
                if (!ok || resp == null) {
                    ex.sendResponseHeaders(400, -1);
                    ex.close();
                    return;
                }
                ex.getResponseHeaders().set("Content-Type", "application/octet-stream");
                ex.sendResponseHeaders(200, resp.length);
                OutputStream os = ex.getResponseBody();
                os.write(resp);
                os.close();
                ex.close();
            }
        });
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
        try {
            Thread.sleep(10 * 60 * 1000L);
        } catch (InterruptedException ignored) {
        } finally {
            server.stop(0);
        }
    }
}
`
	writeSrc("SecretsTestServer.java", harnessSrc)

	compileArgs := append([]string{"-cp", tmpDir, "-d", tmpDir}, srcFiles...)
	if out, err := exec.Command(javacBin, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile SecretsTestServer: %v\n%s", err, string(out))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, javaBin, "-cp", tmpDir, "SecretsTestServer", connClass, hex.EncodeToString(psk), strconv.Itoa(redisPort), redisPass)
	cmd.Env = append(os.Environ(),
		"AWS_ACCESS_KEY_ID=AKIAENVDIRECT123",
		"AWS_SECRET_ACCESS_KEY=aws-env-secret-plain-456",
		"ALIBABA_CLOUD_ACCESS_KEY_ID=LTAIEnvDirect",
		"MINIO_ROOT_PASSWORD=minio-env-root-pass",
		"NON_SECRET_PROC_ENV=proc-env-noise-val",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	stderrBuf := &lockedStderrBuffer{}
	cmd.Stderr = stderrBuf
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})

	readyCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if port, ok := strings.CutPrefix(sc.Text(), "READY:"); ok {
				readyCh <- port
				return
			}
		}
		readyCh <- ""
	}()

	select {
	case port := <-readyCh:
		if port == "" {
			t.Fatalf("SecretsTestServer exited before READY; stderr:\n%s", stderrBuf.String())
		}
		return "http://127.0.0.1:" + port + "/nnep"
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for SecretsTestServer READY; stderr:\n%s", stderrBuf.String())
		return ""
	}
}

func TestJavaSecretsPluginBytecodeLimitsAndSingleClass(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	compiled := setupM4CompiledLayerOverrides(t, jdk8)
	raw := compiled[assets.PluginIDJavaCodeExecSecrets]
	if len(raw) == 0 || len(raw) > assets.JavaCodeExecMaxClassBytes {
		t.Fatalf("unexpected JavaCodeExecSecretsPlugin size %d", len(raw))
	}
	if _, fqcn, err := javaclass.RandomizeClassName(raw, "Plugin"); err != nil || fqcn == "" {
		t.Fatalf("RandomizeClassName(JavaCodeExecSecretsPlugin) failed: %v", err)
	}
}

func TestJavaSecretsHarvestAndRedisExecRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM4CompiledLayerOverrides(t, jdk8)
	jdk17 := findModernJDKHomeForInstrumentTest(t)

	const redisPass = "redis-secret-pass!"
	redisSrv := startLocalRESP2Server(t, redisPass)

	psk := bytes.Repeat([]byte{0x5a}, 32)
	endpoint := startSecretsTestJVM(t, jdk17, psk, redisSrv.port, redisPass)

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Secrets-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Full plaintext scan across all 6 categories.
	scanEnv, err := svc.HarvestJavaSecrets(ctx, AdminActor(), site.ID, JavaSecretsScanInput{})
	if err != nil || scanEnv.Status != "ok" {
		t.Fatalf("HarvestJavaSecrets failed: env=%+v err=%v", scanEnv, err)
	}
	if scanEnv.Panel != javaexec.PanelSecrets || scanEnv.Action != "scan" {
		t.Fatalf("unexpected envelope metadata: %+v", scanEnv)
	}
	scanData, ok := scanEnv.Data.(JavaSecretsScanData)
	if !ok {
		t.Fatalf("expected JavaSecretsScanData, got %T", scanEnv.Data)
	}
	if scanData.MaxItems != 500 || scanData.TotalItems == 0 {
		t.Fatalf("unexpected scan totals: %+v", scanData)
	}

	serialized := fmt.Sprintf("%+v", scanData.Items)
	for _, forbiddenMask := range []string{"[REDACTED", "••••", "<SITE_PSK_REDACTED>"} {
		if strings.Contains(serialized, forbiddenMask) {
			t.Fatalf("found forbidden redaction marker %q in scan output", forbiddenMask)
		}
	}
	// Verify plaintext extraction across all 6 categories!
	expectedPlaintexts := []string{
		"plain-master-secret-999",
		"NacosPlainSecret!1",
		"nacos-pass-plain",
		"ApolloPlainToken#2",
		"cfgpass-plain",
		"consul-acl-token-plain",
		"sa-token-jwt-secret-plain",
		"hmac-sha256-plain-secret-key-0123456789",
		"-----BEGIN PRIVATE KEY-----",
		"oauth2-client-secret-plain",
		"TOMCAT_SESS_001",
		"SHIRO_SESS_002",
		"SPRING_SESS_003",
		"LTAI5tAliyunKey",
		"AliyunSecretPlain",
		"AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		"AKIDTencentSecretId",
		"HUAWEIAKPLAIN",
		"minioAdminSecretPlain",
		"AKIAENVDIRECT123",
		redisPass,
	}
	for _, needle := range expectedPlaintexts {
		if !strings.Contains(serialized, needle) {
			t.Fatalf("expected plaintext secret %q in scan items, counts=%+v", needle, scanData.Counts)
		}
	}
	for _, item := range scanData.Items {
		cat, _ := item["category"].(string)
		src, _ := item["source"].(string)
		ps, _ := item["property_source"].(string)
		if cat == "env" && (src == "system_property" || src == "process_env") {
			t.Fatalf("unexpected redundant env item from system/process source: %+v", item)
		}
		if ps == "systemProperties" || ps == "systemEnvironment" {
			t.Fatalf("unexpected item from system property source %q: %+v", ps, item)
		}
	}
	for _, forbiddenNoise := range []string{"sys-prop-noise-val", "proc-env-noise-val", "java.vendor.url.bug"} {
		if strings.Contains(serialized, forbiddenNoise) {
			t.Fatalf("found redundant system property / process env noise %q in secrets scan output", forbiddenNoise)
		}
	}

	// Verify Redis handles registered on hostBridge.
	var factoryHandleID, jedisHandleID, redissonHandleID string
	for _, h := range scanData.RedisHandles {
		hid, _ := h["redis_handle_id"].(string)
		ct, _ := h["client_type"].(string)
		switch ct {
		case "spring_redis_connection_factory":
			factoryHandleID = hid
		case "jedis_pool":
			jedisHandleID = hid
		case "redisson":
			redissonHandleID = hid
		}
	}
	if factoryHandleID == "" || jedisHandleID == "" || redissonHandleID == "" {
		t.Fatalf("expected all 3 Redis handles registered, got %+v", scanData.RedisHandles)
	}

	// 2. Category filtering + max_items cap.
	filteredEnv, err := svc.HarvestJavaSecrets(ctx, AdminActor(), site.ID, JavaSecretsScanInput{
		Categories: []string{"jwt", "redis"},
		MaxItems:   4,
	})
	if err != nil || filteredEnv.Status != "ok" {
		t.Fatalf("filtered HarvestJavaSecrets failed: env=%+v err=%v", filteredEnv, err)
	}
	filteredData, ok := filteredEnv.Data.(JavaSecretsScanData)
	if !ok {
		t.Fatalf("expected JavaSecretsScanData, got %T", filteredEnv.Data)
	}
	if len(filteredData.Items) > 4 || !filteredData.Truncated {
		t.Fatalf("expected max_items=4 truncation, got len=%d truncated=%v", len(filteredData.Items), filteredData.Truncated)
	}
	for _, item := range filteredData.Items {
		if item["category"] != "jwt" && item["category"] != "redis" {
			t.Fatalf("unexpected category in filtered scan: %+v", item)
		}
	}

	// 3. InspectJavaRedis via RedisConnectionFactory handle (zero password passed by caller!).
	pingHandleEnv, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		RedisHandleID: factoryHandleID,
		Command:       "PING",
	})
	if err != nil || pingHandleEnv.Status != "ok" {
		t.Fatalf("InspectJavaRedis(PING via factory handle) failed: env=%+v err=%v", pingHandleEnv, err)
	}
	pingData, ok := pingHandleEnv.Data.(JavaRedisExecData)
	if !ok {
		t.Fatalf("expected JavaRedisExecData, got %T", pingHandleEnv.Data)
	}
	if pingData.ExecutionMode != "handle_factory" || pingData.ReplyText != "PONG" {
		t.Fatalf("unexpected factory PING result: %+v", pingData)
	}

	getHandleEnv, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		RedisHandleID: factoryHandleID,
		Command:       "GET",
		Args:          []string{"app:secret:token"},
	})
	if err != nil || getHandleEnv.Status != "ok" {
		t.Fatalf("InspectJavaRedis(GET via factory handle) failed: env=%+v err=%v", getHandleEnv, err)
	}
	if d, ok := getHandleEnv.Data.(JavaRedisExecData); !ok || d.ReplyText != "initial-secret-val" {
		t.Fatalf("expected initial-secret-val, got %+v", getHandleEnv.Data)
	}

	// Also verify JedisPool & Redisson handle reuse (zero password passed!).
	jedisPing, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		RedisHandleID: jedisHandleID,
		Command:       "SCAN 0",
	})
	if err != nil || jedisPing.Status != "ok" {
		t.Fatalf("InspectJavaRedis(SCAN via jedis handle) failed: env=%+v err=%v", jedisPing, err)
	}
	redissonInfo, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		RedisHandleID: redissonHandleID,
		Command:       "INFO",
	})
	if err != nil || redissonInfo.Status != "ok" {
		t.Fatalf("InspectJavaRedis(INFO via redisson handle) failed: env=%+v err=%v", redissonInfo, err)
	}
	if d, ok := redissonInfo.Data.(JavaRedisExecData); !ok || !strings.Contains(d.ReplyText, "redis_version:7.2.4") {
		t.Fatalf("unexpected redisson INFO reply: %+v", redissonInfo.Data)
	}

	// Verify CLIENT LIST & CONFIG GET allowed in read-only mode.
	for _, roCmd := range []string{"CLIENT LIST", "CONFIG GET maxmemory", "DBSIZE"} {
		roEnv, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
			Host:     "127.0.0.1",
			Port:     redisSrv.port,
			Password: redisPass,
			Database: 2,
			Command:  roCmd,
		})
		if err != nil || roEnv.Status != "ok" {
			t.Fatalf("InspectJavaRedis(%q) failed: env=%+v err=%v", roCmd, roEnv, err)
		}
	}

	// 4. Read-only mode must reject write/admin commands with read_only_violation.
	for _, writeCmd := range []string{"SET foo bar", "DEL app:secret:token", "CONFIG SET maxmemory 1", "CLIENT KILL 127.0.0.1:1234", "FLUSHALL"} {
		if _, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
			RedisHandleID: factoryHandleID,
			Command:       writeCmd,
		}); err == nil {
			t.Fatalf("expected read_only_violation for %q", writeCmd)
		} else if code, _ := javaexec.IsErrorCode(err); code != "read_only_violation" {
			t.Fatalf("expected read_only_violation for %q, got %v", writeCmd, err)
		}
	}

	// 5. ExecJavaRedis allows SET + GET + DEL across handle and direct socket.
	setEnv, err := svc.ExecJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		RedisHandleID: factoryHandleID,
		Command:       "SET",
		Args:          []string{"m4:runtime:key", "plaintext-m4-val"},
	})
	if err != nil || setEnv.Status != "ok" {
		t.Fatalf("ExecJavaRedis(SET) failed: env=%+v err=%v", setEnv, err)
	}
	verifyGet, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		Host:     "127.0.0.1",
		Port:     redisSrv.port,
		Password: redisPass,
		Command:  "GET m4:runtime:key",
	})
	if err != nil || verifyGet.Status != "ok" {
		t.Fatalf("expected ok via direct RESP2 socket, got env=%+v err=%v", verifyGet, err)
	}
	if d, ok := verifyGet.Data.(JavaRedisExecData); !ok || d.ReplyText != "plaintext-m4-val" {
		t.Fatalf("expected plaintext-m4-val via direct RESP2 socket, got %+v", verifyGet.Data)
	}
	delEnv, err := svc.ExecJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		Host:     "127.0.0.1",
		Port:     redisSrv.port,
		Password: redisPass,
		Command:  "DEL m4:runtime:key",
	})
	if err != nil || delEnv.Status != "ok" {
		t.Fatalf("ExecJavaRedis(DEL) failed: env=%+v err=%v", delEnv, err)
	}

	// 6. Inline whitespace command ("PING\tbar") via Go service and direct Java plugin layer,
	// plus strict RESP2 length header error handling (*abc / $abc / $-2 / :abc vs valid $-1 nil).
	tabPingEnv, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		Host:     "127.0.0.1",
		Port:     redisSrv.port,
		Password: redisPass,
		Command:  "PING\tbar",
	})
	if err != nil || tabPingEnv.Status != "ok" {
		t.Fatalf("InspectJavaRedis(PING\\tbar) failed: env=%+v err=%v", tabPingEnv, err)
	}
	if d, ok := tabPingEnv.Data.(JavaRedisExecData); !ok || d.ReplyText != "bar" {
		t.Fatalf("expected PING\\tbar reply_text=bar, got %+v", tabPingEnv.Data)
	}

	call, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient: %v", err)
	}
	defer call.cancel()
	directTabResp, err := svc.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.SecretsLayerID, javaexec.SecretsPluginVer, map[string]any{
		"action":   []byte("redis_read"),
		"host":     []byte("127.0.0.1"),
		"port":     []byte(strconv.Itoa(redisSrv.port)),
		"password": []byte(redisPass),
		"command":  []byte("PING\tbar"),
	}, 10000)
	if err != nil || !directTabResp.OK || ntlv.ScalarString(directTabResp.Data["ok"]) != "1" {
		t.Fatalf("direct secrets layer PING\\tbar failed: resp=%+v err=%v", directTabResp, err)
	}
	if ntlv.ScalarString(directTabResp.Data["reply_text"]) != "bar" {
		t.Fatalf("expected direct PING\\tbar reply_text=bar, got %+v", directTabResp.Data)
	}

	// Valid $-1 nil bulk string still succeeds as ReplyType="nil".
	nilEnv, err := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
		Host:     "127.0.0.1",
		Port:     redisSrv.port,
		Password: redisPass,
		Command:  "GET missing:m4:key",
	})
	if err != nil || nilEnv.Status != "ok" {
		t.Fatalf("InspectJavaRedis(GET missing) failed: env=%+v err=%v", nilEnv, err)
	}
	if d, ok := nilEnv.Data.(JavaRedisExecData); !ok || d.ReplyType != "nil" {
		t.Fatalf("expected ReplyType=nil for $-1, got %+v", nilEnv.Data)
	}

	// Malformed RESP2 length headers must fail with redis_io_error rather than being treated as nil.
	for _, malformedPayload := range []string{"*abc\r\n", "$abc\r\n", "$-2\r\n", ":abc\r\n"} {
		badLn, lerr := net.Listen("tcp", "127.0.0.1:0")
		if lerr != nil {
			t.Fatalf("listen malformed RESP2 server: %v", lerr)
		}
		badAddr, ok := badLn.Addr().(*net.TCPAddr)
		if !ok {
			_ = badLn.Close()
			t.Fatalf("expected *net.TCPAddr, got %T", badLn.Addr())
		}
		go func(ln net.Listener, payload string) {
			defer ln.Close()
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			defer c.Close()
			_, _ = readRESP2Array(bufio.NewReader(c))
			_, _ = io.WriteString(c, payload)
		}(badLn, malformedPayload)

		badEnv, berr := svc.InspectJavaRedis(ctx, AdminActor(), site.ID, JavaRedisExecInput{
			Host:    "127.0.0.1",
			Port:    badAddr.Port,
			Command: "PING",
		})
		if berr != nil {
			t.Fatalf("InspectJavaRedis(%q) RPC error: %v", malformedPayload, berr)
		}
		if badEnv.Status != "error" || badEnv.ErrorCode != "redis_io_error" {
			t.Fatalf("expected redis_io_error for malformed RESP2 %q, got env=%+v", malformedPayload, badEnv)
		}
	}

	// 7. Verify append-only java_exec_history recorded PanelSecrets entries in plaintext.
	hist, err := svc.ListJavaExecHistory(ctx, site.ID, store.JavaExecHistoryQuery{
		Panel:           javaexec.PanelSecrets,
		Limit:           20,
		IncludeResponse: "all",
	})
	if err != nil {
		t.Fatalf("ListJavaExecHistory(PanelSecrets): %v", err)
	}
	if len(hist) < 5 {
		t.Fatalf("expected >=5 PanelSecrets history entries, got %d", len(hist))
	}
}

func TestJavaScriptedPluginsSecretsAndRedisV2(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM4CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)

	ctx := context.Background()
	wsDir := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	list, err := svc.ListJavaScriptedPlugins(ctx, "")
	if err != nil {
		t.Fatalf("ListJavaScriptedPlugins: %v", err)
	}
	byID := make(map[string]JavaScriptedPlugin, len(list))
	for _, p := range list {
		byID[p.ID] = p
	}
	for _, id := range []string{"recipe_spring_env_reader", "recipe_memory_secrets_quick", "recipe_redis_probe"} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("missing builtin recipe %s", id)
		}
	}
	if !strings.Contains(byID["recipe_spring_env_reader"].Source, "SpringApplicationShutdownHook") {
		t.Fatalf("recipe_spring_env_reader missing SpringApplicationShutdownHook upgrade")
	}

	// Verify v1 -> v2 upgrade path preserves user edits/deletions and adds new v2 recipes.
	v1Dir := t.TempDir()
	v1Svc, err := Open(Options{WorkspaceDir: v1Dir})
	if err != nil {
		t.Fatalf("Open v1Dir: %v", err)
	}
	if err := v1Svc.DeleteJavaScriptedPlugin(ctx, AdminActor(), "recipe_memory_secrets_quick"); err != nil {
		t.Fatalf("Delete recipe_memory_secrets_quick: %v", err)
	}
	if err := v1Svc.DeleteJavaScriptedPlugin(ctx, AdminActor(), "recipe_redis_probe"); err != nil {
		t.Fatalf("Delete recipe_redis_probe: %v", err)
	}
	if err := v1Svc.store.SetAppSetting(ctx, builtinJavaScriptedPluginsSeedKey, ""); err != nil {
		t.Fatalf("reset v2 seed key: %v", err)
	}
	if err := v1Svc.DeleteJavaScriptedPlugin(ctx, AdminActor(), "recipe_agent_detector"); err != nil {
		t.Fatalf("Delete recipe_agent_detector: %v", err)
	}
	_ = v1Svc.Close()

	upgradedSvc, err := Open(Options{WorkspaceDir: v1Dir})
	if err != nil {
		t.Fatalf("Reopen upgraded v1->v2: %v", err)
	}
	t.Cleanup(func() { _ = upgradedSvc.Close() })
	upList, err := upgradedSvc.ListJavaScriptedPlugins(ctx, "")
	if err != nil {
		t.Fatalf("ListJavaScriptedPlugins upgraded: %v", err)
	}
	upMap := make(map[string]bool, len(upList))
	for _, p := range upList {
		upMap[p.ID] = true
	}
	if upMap["recipe_agent_detector"] {
		t.Fatal("deleted v1 builtin recipe_agent_detector must not be resurrected during v1->v2 upgrade")
	}
	if !upMap["recipe_memory_secrets_quick"] || !upMap["recipe_redis_probe"] {
		t.Fatalf("expected new v2 recipes added on upgrade, got %+v", upMap)
	}

	// Run the 3 recipes against a real JVM + real local RESP2 server!
	const redisPass = "recipe-redis-pass"
	redisSrv := startLocalRESP2Server(t, redisPass)
	psk := bytes.Repeat([]byte{0x6b}, 32)
	endpoint := startSecretsTestJVM(t, jdk17, psk, redisSrv.port, redisPass)

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Scripted-Secrets-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	envRes, err := svc.RunJavaScriptedPlugin(ctx, AdminActor(), site.ID, "recipe_spring_env_reader", JavaScriptedPluginRunInput{
		Params: map[string]string{"filter": "master"},
	})
	if err != nil || envRes.Status != "ok" {
		t.Fatalf("recipe_spring_env_reader failed: env=%+v err=%v", envRes, err)
	}
	if d, ok := envRes.Data.(JavaSnippetRunData); !ok || !strings.Contains(d.Result, "plain-master-secret-999") {
		t.Fatalf("recipe_spring_env_reader expected plain-master-secret-999, got %+v", envRes.Data)
	}

	quickRes, err := svc.RunJavaScriptedPlugin(ctx, AdminActor(), site.ID, "recipe_memory_secrets_quick", JavaScriptedPluginRunInput{})
	if err != nil || quickRes.Status != "ok" {
		t.Fatalf("recipe_memory_secrets_quick failed: env=%+v err=%v", quickRes, err)
	}
	if d, ok := quickRes.Data.(JavaSnippetRunData); !ok ||
		!strings.Contains(d.Result, "sa-token-jwt-secret-plain") ||
		!strings.Contains(d.Result, "AKIAENVDIRECT123") {
		t.Fatalf("recipe_memory_secrets_quick missing expected secrets: %+v", quickRes.Data)
	}

	redisRes, err := svc.RunJavaScriptedPlugin(ctx, AdminActor(), site.ID, "recipe_redis_probe", JavaScriptedPluginRunInput{
		Params: map[string]string{
			"host":     "127.0.0.1",
			"port":     strconv.Itoa(redisSrv.port),
			"password": redisPass,
			"command":  "PING",
		},
	})
	if err != nil || redisRes.Status != "ok" {
		t.Fatalf("recipe_redis_probe failed: env=%+v err=%v", redisRes, err)
	}
	if d, ok := redisRes.Data.(JavaSnippetRunData); !ok || !strings.Contains(d.Result, "+PONG") {
		t.Fatalf("recipe_redis_probe expected +PONG, got %+v", redisRes.Data)
	}
}
