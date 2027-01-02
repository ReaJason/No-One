package dbmanager

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"noone/internal/javaclass"
)

func TestBorrowFromPoolConfigAndConnectionSpec(t *testing.T) {
	// 1. Validation: BorrowFromPool requires PoolLocator or URLOverride, and allows empty Host/Username/Password.
	invalidCfg := ConnectionConfig{
		Name:   "borrow-empty",
		Engine: EngineMySQL,
		Java: &JavaConnectionOptions{
			BorrowFromPool: true,
		},
	}
	if err := invalidCfg.Validate(); err == nil {
		t.Fatal("expected Validate() error when BorrowFromPool=true without pool_locator or url_override")
	}

	validCfg := ConnectionConfig{
		Name:   "borrow-hikari",
		Engine: EngineMySQL,
		Java: &JavaConnectionOptions{
			BorrowFromPool: true,
			PoolLocator: &PoolLocator{
				SourceType:   "spring_bean",
				ContextLabel: "embedded-springboot:/api",
				BeanName:     "dataSource",
				PoolClass:    "com.zaxxer.hikari.HikariDataSource",
				JDBCURL:      "jdbc:mysql://10.0.0.8:3306/appdb",
				DriverClass:  "com.mysql.cj.jdbc.Driver",
				IdentityHash: "7a4f1b2c",
			},
		},
	}
	if err := validCfg.Validate(); err != nil {
		t.Fatalf("valid borrow config rejected: %v", err)
	}

	// 2. BuildConnectionSpec must not synthesize broken "jdbc:<engine>://:port/" URLs when Host is empty.
	for _, eng := range []string{EngineMySQL, EnginePostgreSQL, EngineOracle, EngineDM, EngineSQLServer, EngineSQLite, EngineGeneric} {
		cfg := validCfg
		cfg.Engine = eng
		spec, err := BuildConnectionSpec("java", cfg)
		if err != nil {
			t.Fatalf("BuildConnectionSpec(java, %s): %v", eng, err)
		}
		if !spec.BorrowFromPool {
			t.Fatalf("spec.BorrowFromPool = false for %s", eng)
		}
		if strings.Contains(spec.URL, "://:") || strings.Contains(spec.URL, "@//:") || spec.URL == "jdbc:sqlite:" {
			t.Fatalf("broken empty-host URL synthesized for %s: %q", eng, spec.URL)
		}
		if spec.URL != validCfg.Java.PoolLocator.JDBCURL {
			t.Fatalf("spec.URL = %q, want %q", spec.URL, validCfg.Java.PoolLocator.JDBCURL)
		}
		if spec.PoolBeanName != "dataSource" || spec.PoolIdentityHash != "7a4f1b2c" {
			t.Fatalf("pool locator fields missing on spec: %+v", spec)
		}
		wire := spec.ToMap()
		if wire["borrow_from_pool"] != true {
			t.Fatalf("ToMap borrow_from_pool = %#v, want true", wire["borrow_from_pool"])
		}
		locMap, ok := wire["pool_locator"].(map[string]any)
		if !ok || locMap["bean_name"] != "dataSource" || locMap["identity_hash"] != "7a4f1b2c" {
			t.Fatalf("ToMap pool_locator = %#v", wire["pool_locator"])
		}
	}

	// 3. BorrowFromPool without JDBCURL keeps spec.URL empty rather than synthesizing broken URLs.
	noURLCfg := ConnectionConfig{
		Name:   "borrow-by-bean",
		Engine: EnginePostgreSQL,
		Java: &JavaConnectionOptions{
			BorrowFromPool: true,
			PoolLocator: &PoolLocator{
				BeanName: "secondaryDataSource",
			},
		},
	}
	noURLSpec, err := BuildConnectionSpec("java", noURLCfg)
	if err != nil {
		t.Fatalf("BuildConnectionSpec(noURL): %v", err)
	}
	if noURLSpec.URL != "" {
		t.Fatalf("expected empty spec.URL when Host and JDBCURL are empty, got %q", noURLSpec.URL)
	}

	// 4. BuildPluginArgs forwards allowed_roots when provided.
	args := BuildPluginArgs(ActionParams{
		Action:       "open",
		ConnSpec:     noURLSpec,
		AllowedRoots: []string{"/var/data", "/opt/app"},
		ReadOnly:     true,
	})
	roots, ok := args["allowed_roots"].([]any)
	if !ok || len(roots) != 2 || roots[0] != "/var/data" {
		t.Fatalf("allowed_roots in BuildPluginArgs = %#v", args["allowed_roots"])
	}
}

func TestNormalizeSiteInspectionPreservesPoolLocatorAndDecryptedSecrets(t *testing.T) {
	raw := &SiteInspectionResult{
		Runtime: &RuntimeInfo{Language: "java", Version: "1.8.0", OS: "Linux"},
		Candidates: []DiscoveredDatabaseCandidate{
			{
				SourceType:        "framework_config",
				SourceDetail:      "/app/application.properties#spring.datasource",
				Confidence:        "high",
				URL:               "jdbc:mysql://10.0.0.9:3306/orders",
				Username:          "orders_user",
				Password:          "DecryptedPlain!42",
				DecryptedVia:      "jasypt",
				RawEncryptedValue: "ENC(AbCdEf123==)",
			},
			{
				SourceType:   "memory_pool",
				SourceDetail: "spring:bean:ordersDataSource",
				Confidence:   "high",
				PoolType:     "hikari",
				URL:          "jdbc:mysql://10.0.0.9:3306/orders",
				Username:     "orders_user",
				Password:     "",
				Borrowable:   true,
				PoolLocator: &PoolLocator{
					SourceType:   "spring_bean",
					ContextLabel: "embedded-springboot:/orders",
					BeanName:     "ordersDataSource",
					PoolClass:    "com.zaxxer.hikari.HikariDataSource",
					JDBCURL:      "jdbc:mysql://10.0.0.9:3306/orders",
					DriverClass:  "com.mysql.cj.jdbc.Driver",
					IdentityHash: "abc123",
				},
			},
		},
	}

	norm := NormalizeSiteInspection("site-1", "java", raw, nil)
	if len(norm.Candidates) != 1 {
		t.Fatalf("expected deduplicated candidate, got %d", len(norm.Candidates))
	}
	c := norm.Candidates[0]
	if c.Password != "DecryptedPlain!42" || c.SuggestedConfig.Password != "DecryptedPlain!42" {
		t.Fatalf("plaintext decrypted password lost: cand=%q sug=%q", c.Password, c.SuggestedConfig.Password)
	}
	if c.DecryptedVia != "jasypt" || c.RawEncryptedValue != "ENC(AbCdEf123==)" {
		t.Fatalf("decryption metadata lost: via=%q raw=%q", c.DecryptedVia, c.RawEncryptedValue)
	}
	if !c.Borrowable || c.PoolLocator == nil || c.PoolLocator.BeanName != "ordersDataSource" {
		t.Fatalf("pool_locator lost on merged candidate: %+v", c)
	}
	if c.SuggestedConfig.Java == nil || c.SuggestedConfig.Java.PoolLocator == nil || c.SuggestedConfig.Java.PoolLocator.IdentityHash != "abc123" {
		t.Fatalf("SuggestedConfig.Java.PoolLocator missing: %+v", c.SuggestedConfig.Java)
	}

	// Candidate with PoolLocator and empty password defaults SuggestedConfig.Java.BorrowFromPool=true.
	poolOnly := NormalizeSiteInspection("site-2", "java", &SiteInspectionResult{
		Candidates: []DiscoveredDatabaseCandidate{
			{
				SourceType: "memory_pool",
				Confidence: "high",
				URL:        "jdbc:postgresql://pg.internal:5432/prod",
				PoolLocator: &PoolLocator{
					SourceType:   "spring_bean",
					BeanName:     "prodDs",
					PoolClass:    "com.alibaba.druid.pool.DruidDataSource",
					JDBCURL:      "jdbc:postgresql://pg.internal:5432/prod",
					IdentityHash: "9988",
				},
			},
		},
	}, nil)
	if len(poolOnly.Candidates) != 1 || poolOnly.Candidates[0].SuggestedConfig.Java == nil || !poolOnly.Candidates[0].SuggestedConfig.Java.BorrowFromPool {
		t.Fatalf("expected BorrowFromPool=true when password empty and PoolLocator present: %+v", poolOnly.Candidates)
	}
}

func TestJavaRealJVMPoolBorrowEmbeddedSpringAndDecrypt(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping external runtime/OS tool test in short mode")
	}
	javac8, java8 := findJDK8Tools(t)
	if javac8 == "" || java8 == "" {
		t.Skip("JDK 8 javac/java supporting -source 1.5 -target 1.5 not found")
	}

	repoRoot := findRepoRootFromDBManager(t)
	inspSrc := filepath.Join(repoRoot, "runtimes", "plugins", "db_inspector", "java", "DbInspectorPlugin.java")
	mgrSrc := filepath.Join(repoRoot, "runtimes", "plugins", "db_manager", "java", "DbManagerPlugin.java")

	buildDir := t.TempDir()
	compileJava15Plugin(t, javac8, inspSrc, buildDir, "DbInspectorPlugin")
	compileJava15Plugin(t, javac8, mgrSrc, buildDir, "DbManagerPlugin")

	inspBytes, err := os.ReadFile(filepath.Join(buildDir, "DbInspectorPlugin.class"))
	if err != nil {
		t.Fatalf("read DbInspectorPlugin.class: %v", err)
	}
	mgrBytes, err := os.ReadFile(filepath.Join(buildDir, "DbManagerPlugin.class"))
	if err != nil {
		t.Fatalf("read DbManagerPlugin.class: %v", err)
	}

	// Randomize top-level class names to verify zero cross-plugin class-name coupling.
	inspRand, inspFQCN, err := javaclass.RandomizeClassName(inspBytes, "Plugin")
	if err != nil {
		t.Fatalf("RandomizeClassName(DbInspectorPlugin): %v", err)
	}
	mgrRand, mgrFQCN, err := javaclass.RandomizeClassName(mgrBytes, "Plugin")
	if err != nil {
		t.Fatalf("RandomizeClassName(DbManagerPlugin): %v", err)
	}

	inspClassFile := filepath.Join(buildDir, filepath.FromSlash(strings.ReplaceAll(inspFQCN, ".", "/")+".class"))
	mgrClassFile := filepath.Join(buildDir, filepath.FromSlash(strings.ReplaceAll(mgrFQCN, ".", "/")+".class"))
	if err := os.MkdirAll(filepath.Dir(inspClassFile), 0o755); err != nil {
		t.Fatalf("MkdirAll insp: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(mgrClassFile), 0o755); err != nil {
		t.Fatalf("MkdirAll mgr: %v", err)
	}
	if err := os.WriteFile(inspClassFile, inspRand, 0o600); err != nil {
		t.Fatalf("write randomized inspector class: %v", err)
	}
	if err := os.WriteFile(mgrClassFile, mgrRand, 0o600); err != nil {
		t.Fatalf("write randomized manager class: %v", err)
	}

	// Create temporary Spring Boot, Jasypt, Druid, JDBC Pool, and test harness classes in buildDir (never in plugins/*/java).
	harnessDir := filepath.Join(buildDir, "harness")
	writeHarnessFile(t, filepath.Join(harnessDir, "org", "springframework", "context", "ApplicationContext.java"), `
package org.springframework.context;
import java.util.Map;
public interface ApplicationContext {
    String getId();
    String getApplicationName();
    ApplicationContext getParent();
    Map getBeansOfType(Class type, boolean includeNonSingletons, boolean allowEagerInit);
    Object getEnvironment();
}
`)
	writeHarnessFile(t, filepath.Join(harnessDir, "org", "springframework", "core", "env", "PropertySource.java"), `
package org.springframework.core.env;
public interface PropertySource {
    String getName();
    Object getProperty(String name);
    String[] getPropertyNames();
}
`)
	writeHarnessFile(t, filepath.Join(harnessDir, "org", "springframework", "core", "env", "ConfigurableEnvironment.java"), `
package org.springframework.core.env;
import java.util.List;
public interface ConfigurableEnvironment {
    List getPropertySources();
    String getProperty(String key);
}
`)
	writeHarnessFile(t, filepath.Join(harnessDir, "org", "jasypt", "encryption", "StringEncryptor.java"), `
package org.jasypt.encryption;
public interface StringEncryptor {
    String encrypt(String message);
    String decrypt(String encryptedMessage);
}
`)
	writeHarnessFile(t, filepath.Join(harnessDir, "com", "alibaba", "druid", "filter", "config", "ConfigTools.java"), `
package com.alibaba.druid.filter.config;
public final class ConfigTools {
    public static String decrypt(String cipherText) {
        if ("DRUID_DEFAULT_CIPHER_AAAA1111BBBB2222CCCC3333DDDD4444".equals(cipherText)) {
            return "DruidSingleArgPlain#2026";
        }
        throw new IllegalArgumentException("invalid default cipher");
    }
    public static String decrypt(String publicKey, String cipherText) {
        if ("PUBKEY_CUSTOM_999".equals(publicKey) && "DRUID_KEYED_CIPHER_AAAA1111BBBB2222CCCC3333DDDD4444".equals(cipherText)) {
            return "DruidTwoArgPlain!99";
        }
        throw new IllegalArgumentException("invalid keyed cipher");
    }
}
`)
	writeHarnessFile(t, filepath.Join(harnessDir, "test", "SpringApplicationShutdownHook.java"), `
package test;
import java.util.LinkedHashSet;
import java.util.Set;
public class SpringApplicationShutdownHook extends Thread {
    public final Set contexts = new LinkedHashSet();
    public final Set closedContexts = new LinkedHashSet();
    public void run() {}
}
`)
	writeHarnessFile(t, filepath.Join(harnessDir, "test", "BorrowHarness.java"), `
package test;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.InputStream;
import java.io.PrintWriter;
import java.io.Reader;
import java.lang.reflect.Field;
import java.math.BigDecimal;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.charset.StandardCharsets;
import java.sql.Array;
import java.sql.Blob;
import java.sql.CallableStatement;
import java.sql.Clob;
import java.sql.Connection;
import java.sql.DatabaseMetaData;
import java.sql.Date;
import java.sql.NClob;
import java.sql.ParameterMetaData;
import java.sql.PreparedStatement;
import java.sql.Ref;
import java.sql.ResultSet;
import java.sql.ResultSetMetaData;
import java.sql.RowId;
import java.sql.SQLException;
import java.sql.SQLWarning;
import java.sql.SQLXML;
import java.sql.Savepoint;
import java.sql.Statement;
import java.sql.Struct;
import java.sql.Time;
import java.sql.Timestamp;
import java.sql.Types;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Calendar;
import java.util.Collections;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.concurrent.Executor;
import java.util.concurrent.Semaphore;
import java.util.concurrent.TimeUnit;
import java.util.zip.GZIPInputStream;
import javax.sql.DataSource;
import org.jasypt.encryption.StringEncryptor;
import org.springframework.context.ApplicationContext;
import org.springframework.core.env.ConfigurableEnvironment;
import org.springframework.core.env.PropertySource;

public class BorrowHarness {

    public static final List EVENTS = Collections.synchronizedList(new ArrayList());

    static class FakeMetaData implements DatabaseMetaData {
        private final String url;
        private final Connection conn;
        FakeMetaData(String url, Connection conn) { this.url = url; this.conn = conn; }
        public String getURL() { return url; }
        public String getDatabaseProductName() { return "MySQL"; }
        public String getDatabaseProductVersion() { return "8.0.36"; }
        public String getDriverName() { return "com.mysql.cj.jdbc.Driver"; }
        public String getDriverVersion() { return "8.0.33"; }
        public int getDriverMajorVersion() { return 8; }
        public int getDriverMinorVersion() { return 0; }
        public boolean supportsTransactions() { return true; }
        public Connection getConnection() { return conn; }
        public boolean allProceduresAreCallable() { return false; }
        public boolean allTablesAreSelectable() { return false; }
        public String getUserName() { return "pool_user"; }
        public boolean isReadOnly() throws SQLException { return conn.isReadOnly(); }
        public boolean nullsAreSortedHigh() { return false; }
        public boolean nullsAreSortedLow() { return false; }
        public boolean nullsAreSortedAtStart() { return false; }
        public boolean nullsAreSortedAtEnd() { return false; }
        public boolean usesLocalFiles() { return false; }
        public boolean usesLocalFilePerTable() { return false; }
        public boolean supportsMixedCaseIdentifiers() { return false; }
        public boolean storesUpperCaseIdentifiers() { return false; }
        public boolean storesLowerCaseIdentifiers() { return false; }
        public boolean storesMixedCaseIdentifiers() { return false; }
        public boolean supportsMixedCaseQuotedIdentifiers() { return false; }
        public boolean storesUpperCaseQuotedIdentifiers() { return false; }
        public boolean storesLowerCaseQuotedIdentifiers() { return false; }
        public boolean storesMixedCaseQuotedIdentifiers() { return false; }
        public String getIdentifierQuoteString() { return String.valueOf((char) 96); }
        public String getSQLKeywords() { return ""; }
        public String getNumericFunctions() { return ""; }
        public String getStringFunctions() { return ""; }
        public String getSystemFunctions() { return ""; }
        public String getTimeDateFunctions() { return ""; }
        public String getSearchStringEscape() { return "\\"; }
        public String getExtraNameCharacters() { return ""; }
        public boolean supportsAlterTableWithAddColumn() { return false; }
        public boolean supportsAlterTableWithDropColumn() { return false; }
        public boolean supportsColumnAliasing() { return false; }
        public boolean nullPlusNonNullIsNull() { return false; }
        public boolean supportsConvert() { return false; }
        public boolean supportsConvert(int a, int b) { return false; }
        public boolean supportsTableCorrelationNames() { return false; }
        public boolean supportsDifferentTableCorrelationNames() { return false; }
        public boolean supportsExpressionsInOrderBy() { return false; }
        public boolean supportsOrderByUnrelated() { return false; }
        public boolean supportsGroupBy() { return false; }
        public boolean supportsGroupByUnrelated() { return false; }
        public boolean supportsGroupByBeyondSelect() { return false; }
        public boolean supportsLikeEscapeClause() { return false; }
        public boolean supportsMultipleResultSets() { return false; }
        public boolean supportsMultipleTransactions() { return false; }
        public boolean supportsNonNullableColumns() { return false; }
        public boolean supportsMinimumSQLGrammar() { return false; }
        public boolean supportsCoreSQLGrammar() { return false; }
        public boolean supportsExtendedSQLGrammar() { return false; }
        public boolean supportsANSI92EntryLevelSQL() { return false; }
        public boolean supportsANSI92IntermediateSQL() { return false; }
        public boolean supportsANSI92FullSQL() { return false; }
        public boolean supportsIntegrityEnhancementFacility() { return false; }
        public boolean supportsOuterJoins() { return false; }
        public boolean supportsFullOuterJoins() { return false; }
        public boolean supportsLimitedOuterJoins() { return false; }
        public String getSchemaTerm() { return ""; }
        public String getProcedureTerm() { return ""; }
        public String getCatalogTerm() { return ""; }
        public boolean isCatalogAtStart() { return false; }
        public String getCatalogSeparator() { return "."; }
        public boolean supportsSchemasInDataManipulation() { return false; }
        public boolean supportsSchemasInProcedureCalls() { return false; }
        public boolean supportsSchemasInTableDefinitions() { return false; }
        public boolean supportsSchemasInIndexDefinitions() { return false; }
        public boolean supportsSchemasInPrivilegeDefinitions() { return false; }
        public boolean supportsCatalogsInDataManipulation() { return false; }
        public boolean supportsCatalogsInProcedureCalls() { return false; }
        public boolean supportsCatalogsInTableDefinitions() { return false; }
        public boolean supportsCatalogsInIndexDefinitions() { return false; }
        public boolean supportsCatalogsInPrivilegeDefinitions() { return false; }
        public boolean supportsPositionedDelete() { return false; }
        public boolean supportsPositionedUpdate() { return false; }
        public boolean supportsSelectForUpdate() { return false; }
        public boolean supportsStoredProcedures() { return false; }
        public boolean supportsSubqueriesInComparisons() { return false; }
        public boolean supportsSubqueriesInExists() { return false; }
        public boolean supportsSubqueriesInIns() { return false; }
        public boolean supportsSubqueriesInQuantifieds() { return false; }
        public boolean supportsCorrelatedSubqueries() { return false; }
        public boolean supportsUnion() { return false; }
        public boolean supportsUnionAll() { return false; }
        public boolean supportsOpenCursorsAcrossCommit() { return false; }
        public boolean supportsOpenCursorsAcrossRollback() { return false; }
        public boolean supportsOpenStatementsAcrossCommit() { return false; }
        public boolean supportsOpenStatementsAcrossRollback() { return false; }
        public int getMaxBinaryLiteralLength() { return 0; }
        public int getMaxCharLiteralLength() { return 0; }
        public int getMaxColumnNameLength() { return 0; }
        public int getMaxColumnsInGroupBy() { return 0; }
        public int getMaxColumnsInIndex() { return 0; }
        public int getMaxColumnsInOrderBy() { return 0; }
        public int getMaxColumnsInSelect() { return 0; }
        public int getMaxColumnsInTable() { return 0; }
        public int getMaxConnections() { return 0; }
        public int getMaxCursorNameLength() { return 0; }
        public int getMaxIndexLength() { return 0; }
        public int getMaxSchemaNameLength() { return 0; }
        public int getMaxProcedureNameLength() { return 0; }
        public int getMaxCatalogNameLength() { return 0; }
        public int getMaxRowSize() { return 0; }
        public boolean doesMaxRowSizeIncludeBlobs() { return false; }
        public int getMaxStatementLength() { return 0; }
        public int getMaxStatements() { return 0; }
        public int getMaxTableNameLength() { return 0; }
        public int getMaxTablesInSelect() { return 0; }
        public int getMaxUserNameLength() { return 0; }
        public int getDefaultTransactionIsolation() { return Connection.TRANSACTION_REPEATABLE_READ; }
        public boolean supportsTransactionIsolationLevel(int level) { return true; }
        public boolean supportsDataDefinitionAndDataManipulationTransactions() { return false; }
        public boolean supportsDataManipulationTransactionsOnly() { return false; }
        public boolean dataDefinitionCausesTransactionCommit() { return false; }
        public boolean dataDefinitionIgnoredInTransactions() { return false; }
        public ResultSet getProcedures(String a, String b, String c) { return null; }
        public ResultSet getProcedureColumns(String a, String b, String c, String d) { return null; }
        public ResultSet getTables(String a, String b, String c, String[] d) { return null; }
        public ResultSet getSchemas() { return null; }
        public ResultSet getCatalogs() { return null; }
        public ResultSet getTableTypes() { return null; }
        public ResultSet getColumns(String a, String b, String c, String d) { return null; }
        public ResultSet getColumnPrivileges(String a, String b, String c, String d) { return null; }
        public ResultSet getTablePrivileges(String a, String b, String c) { return null; }
        public ResultSet getBestRowIdentifier(String a, String b, String c, int d, boolean e) { return null; }
        public ResultSet getVersionColumns(String a, String b, String c) { return null; }
        public ResultSet getPrimaryKeys(String a, String b, String c) { return null; }
        public ResultSet getImportedKeys(String a, String b, String c) { return null; }
        public ResultSet getExportedKeys(String a, String b, String c) { return null; }
        public ResultSet getCrossReference(String a, String b, String c, String d, String e, String f) { return null; }
        public ResultSet getTypeInfo() { return null; }
        public ResultSet getIndexInfo(String a, String b, String c, boolean d, boolean e) { return null; }
        public boolean supportsResultSetType(int type) { return false; }
        public boolean supportsResultSetConcurrency(int a, int b) { return false; }
        public boolean ownUpdatesAreVisible(int type) { return false; }
        public boolean ownDeletesAreVisible(int type) { return false; }
        public boolean ownInsertsAreVisible(int type) { return false; }
        public boolean othersUpdatesAreVisible(int type) { return false; }
        public boolean othersDeletesAreVisible(int type) { return false; }
        public boolean othersInsertsAreVisible(int type) { return false; }
        public boolean updatesAreDetected(int type) { return false; }
        public boolean deletesAreDetected(int type) { return false; }
        public boolean insertsAreDetected(int type) { return false; }
        public boolean supportsBatchUpdates() { return false; }
        public ResultSet getUDTs(String a, String b, String c, int[] d) { return null; }
        public boolean supportsSavepoints() { return false; }
        public boolean supportsNamedParameters() { return false; }
        public boolean supportsMultipleOpenResults() { return false; }
        public boolean supportsGetGeneratedKeys() { return false; }
        public ResultSet getSuperTypes(String a, String b, String c) { return null; }
        public ResultSet getSuperTables(String a, String b, String c) { return null; }
        public ResultSet getAttributes(String a, String b, String c, String d) { return null; }
        public boolean supportsResultSetHoldability(int a) { return false; }
        public int getResultSetHoldability() { return 0; }
        public int getDatabaseMajorVersion() { return 8; }
        public int getDatabaseMinorVersion() { return 0; }
        public int getJDBCMajorVersion() { return 4; }
        public int getJDBCMinorVersion() { return 2; }
        public int getSQLStateType() { return sqlStateSQL; }
        public boolean locatorsUpdateCopy() { return false; }
        public boolean supportsStatementPooling() { return false; }
        public java.sql.RowIdLifetime getRowIdLifetime() { return null; }
        public ResultSet getSchemas(String a, String b) { return null; }
        public boolean supportsStoredFunctionsUsingCallSyntax() { return false; }
        public boolean autoCommitFailureClosesAllResultSets() { return false; }
        public ResultSet getClientInfoProperties() { return null; }
        public ResultSet getFunctions(String a, String b, String c) { return null; }
        public ResultSet getFunctionColumns(String a, String b, String c, String d) { return null; }
        public ResultSet getPseudoColumns(String a, String b, String c, String d) { return null; }
        public boolean generatedKeyAlwaysReturned() { return false; }
        public <T> T unwrap(Class<T> iface) { return null; }
        public boolean isWrapperFor(Class<?> iface) { return false; }
    }

    static class FakeResultSetMetaData implements ResultSetMetaData {
        public int getColumnCount() { return 2; }
        public boolean isAutoIncrement(int c) { return false; }
        public boolean isCaseSensitive(int c) { return false; }
        public boolean isSearchable(int c) { return false; }
        public boolean isCurrency(int c) { return false; }
        public int isNullable(int c) { return columnNoNulls; }
        public boolean isSigned(int c) { return false; }
        public int getColumnDisplaySize(int c) { return 32; }
        public String getColumnLabel(int c) { return c == 1 ? "id" : "secret"; }
        public String getColumnName(int c) { return getColumnLabel(c); }
        public String getSchemaName(int c) { return ""; }
        public int getPrecision(int c) { return 10; }
        public int getScale(int c) { return 0; }
        public String getTableName(int c) { return "users"; }
        public String getCatalogName(int c) { return "appdb"; }
        public int getColumnType(int c) { return c == 1 ? Types.INTEGER : Types.VARCHAR; }
        public String getColumnTypeName(int c) { return c == 1 ? "INT" : "VARCHAR"; }
        public boolean isReadOnly(int c) { return true; }
        public boolean isWritable(int c) { return false; }
        public boolean isDefinitelyWritable(int c) { return false; }
        public String getColumnClassName(int c) { return c == 1 ? "java.lang.Integer" : "java.lang.String"; }
        public <T> T unwrap(Class<T> iface) { return null; }
        public boolean isWrapperFor(Class<?> iface) { return false; }
    }

    static class FakeResultSet implements ResultSet {
        private int idx = -1;
        public boolean next() { idx++; return idx == 0; }
        public void close() {}
        public boolean wasNull() { return false; }
        public String getString(int c) { return c == 1 ? "1" : "pool_borrowed_ok"; }
        public String getString(String s) { return getString(2); }
        public Object getObject(int c) { return c == 1 ? Integer.valueOf(1) : "pool_borrowed_ok"; }
        public Object getObject(String s) { return getObject(2); }
        public ResultSetMetaData getMetaData() { return new FakeResultSetMetaData(); }
        public boolean getBoolean(int c) { return false; }
        public byte getByte(int c) { return 0; }
        public short getShort(int c) { return 0; }
        public int getInt(int c) { return 1; }
        public long getLong(int c) { return 1L; }
        public float getFloat(int c) { return 0f; }
        public double getDouble(int c) { return 0d; }
        public BigDecimal getBigDecimal(int c, int s) { return null; }
        public byte[] getBytes(int c) { return null; }
        public Date getDate(int c) { return null; }
        public Time getTime(int c) { return null; }
        public Timestamp getTimestamp(int c) { return null; }
        public InputStream getAsciiStream(int c) { return null; }
        public InputStream getUnicodeStream(int c) { return null; }
        public InputStream getBinaryStream(int c) { return null; }
        public boolean getBoolean(String s) { return false; }
        public byte getByte(String s) { return 0; }
        public short getShort(String s) { return 0; }
        public int getInt(String s) { return 0; }
        public long getLong(String s) { return 0; }
        public float getFloat(String s) { return 0; }
        public double getDouble(String s) { return 0; }
        public BigDecimal getBigDecimal(String s, int sc) { return null; }
        public byte[] getBytes(String s) { return null; }
        public Date getDate(String s) { return null; }
        public Time getTime(String s) { return null; }
        public Timestamp getTimestamp(String s) { return null; }
        public InputStream getAsciiStream(String s) { return null; }
        public InputStream getUnicodeStream(String s) { return null; }
        public InputStream getBinaryStream(String s) { return null; }
        public SQLWarning getWarnings() { return null; }
        public void clearWarnings() {}
        public String getCursorName() { return null; }
        public int findColumn(String columnLabel) { return "id".equalsIgnoreCase(columnLabel) ? 1 : 2; }
        public Reader getCharacterStream(int c) { return null; }
        public Reader getCharacterStream(String s) { return null; }
        public BigDecimal getBigDecimal(int c) { return null; }
        public BigDecimal getBigDecimal(String s) { return null; }
        public boolean isBeforeFirst() { return false; }
        public boolean isAfterLast() { return false; }
        public boolean isFirst() { return false; }
        public boolean isLast() { return false; }
        public void beforeFirst() {}
        public void afterLast() {}
        public boolean first() { return false; }
        public boolean last() { return false; }
        public int getRow() { return 0; }
        public boolean absolute(int r) { return false; }
        public boolean relative(int r) { return false; }
        public boolean previous() { return false; }
        public void setFetchDirection(int d) {}
        public int getFetchDirection() { return FETCH_FORWARD; }
        public void setFetchSize(int r) {}
        public int getFetchSize() { return 0; }
        public int getType() { return TYPE_FORWARD_ONLY; }
        public int getConcurrency() { return CONCUR_READ_ONLY; }
        public boolean rowUpdated() { return false; }
        public boolean rowInserted() { return false; }
        public boolean rowDeleted() { return false; }
        public void updateNull(int c) {}
        public void updateBoolean(int c, boolean x) {}
        public void updateByte(int c, byte x) {}
        public void updateShort(int c, short x) {}
        public void updateInt(int c, int x) {}
        public void updateLong(int c, long x) {}
        public void updateFloat(int c, float x) {}
        public void updateDouble(int c, double x) {}
        public void updateBigDecimal(int c, BigDecimal x) {}
        public void updateString(int c, String x) {}
        public void updateBytes(int c, byte[] x) {}
        public void updateDate(int c, Date x) {}
        public void updateTime(int c, Time x) {}
        public void updateTimestamp(int c, Timestamp x) {}
        public void updateAsciiStream(int c, InputStream x, int l) {}
        public void updateBinaryStream(int c, InputStream x, int l) {}
        public void updateCharacterStream(int c, Reader x, int l) {}
        public void updateObject(int c, Object x, int s) {}
        public void updateObject(int c, Object x) {}
        public void updateNull(String s) {}
        public void updateBoolean(String s, boolean x) {}
        public void updateByte(String s, byte x) {}
        public void updateShort(String s, short x) {}
        public void updateInt(String s, int x) {}
        public void updateLong(String s, long x) {}
        public void updateFloat(String s, float x) {}
        public void updateDouble(String s, double x) {}
        public void updateBigDecimal(String s, BigDecimal x) {}
        public void updateString(String s, String x) {}
        public void updateBytes(String s, byte[] x) {}
        public void updateDate(String s, Date x) {}
        public void updateTime(String s, Time x) {}
        public void updateTimestamp(String s, Timestamp x) {}
        public void updateAsciiStream(String s, InputStream x, int l) {}
        public void updateBinaryStream(String s, InputStream x, int l) {}
        public void updateCharacterStream(String s, Reader x, int l) {}
        public void updateObject(String s, Object x, int sc) {}
        public void updateObject(String s, Object x) {}
        public void insertRow() {}
        public void updateRow() {}
        public void deleteRow() {}
        public void refreshRow() {}
        public void cancelRowUpdates() {}
        public void moveToInsertRow() {}
        public void moveToCurrentRow() {}
        public Statement getStatement() { return null; }
        public Object getObject(int c, Map<String, Class<?>> m) { return null; }
        public Ref getRef(int c) { return null; }
        public Blob getBlob(int c) { return null; }
        public Clob getClob(int c) { return null; }
        public Array getArray(int c) { return null; }
        public Object getObject(String s, Map<String, Class<?>> m) { return null; }
        public Ref getRef(String s) { return null; }
        public Blob getBlob(String s) { return null; }
        public Clob getClob(String s) { return null; }
        public Array getArray(String s) { return null; }
        public Date getDate(int c, Calendar cal) { return null; }
        public Date getDate(String s, Calendar cal) { return null; }
        public Time getTime(int c, Calendar cal) { return null; }
        public Time getTime(String s, Calendar cal) { return null; }
        public Timestamp getTimestamp(int c, Calendar cal) { return null; }
        public Timestamp getTimestamp(String s, Calendar cal) { return null; }
        public URL getURL(int c) { return null; }
        public URL getURL(String s) { return null; }
        public void updateRef(int c, Ref x) {}
        public void updateRef(String s, Ref x) {}
        public void updateBlob(int c, Blob x) {}
        public void updateBlob(String s, Blob x) {}
        public void updateClob(int c, Clob x) {}
        public void updateClob(String s, Clob x) {}
        public void updateArray(int c, Array x) {}
        public void updateArray(String s, Array x) {}
        public RowId getRowId(int c) { return null; }
        public RowId getRowId(String s) { return null; }
        public void updateRowId(int c, RowId x) {}
        public void updateRowId(String s, RowId x) {}
        public int getHoldability() { return HOLD_CURSORS_OVER_COMMIT; }
        public boolean isClosed() { return false; }
        public void updateNString(int c, String s) {}
        public void updateNString(String s, String v) {}
        public void updateNClob(int c, NClob x) {}
        public void updateNClob(String s, NClob x) {}
        public NClob getNClob(int c) { return null; }
        public NClob getNClob(String s) { return null; }
        public SQLXML getSQLXML(int c) { return null; }
        public SQLXML getSQLXML(String s) { return null; }
        public void updateSQLXML(int c, SQLXML x) {}
        public void updateSQLXML(String s, SQLXML x) {}
        public String getNString(int c) { return null; }
        public String getNString(String s) { return null; }
        public Reader getNCharacterStream(int c) { return null; }
        public Reader getNCharacterStream(String s) { return null; }
        public void updateNCharacterStream(int c, Reader x, long l) {}
        public void updateNCharacterStream(String s, Reader x, long l) {}
        public void updateAsciiStream(int c, InputStream x, long l) {}
        public void updateBinaryStream(int c, InputStream x, long l) {}
        public void updateCharacterStream(int c, Reader x, long l) {}
        public void updateAsciiStream(String s, InputStream x, long l) {}
        public void updateBinaryStream(String s, InputStream x, long l) {}
        public void updateCharacterStream(String s, Reader x, long l) {}
        public void updateBlob(int c, InputStream x, long l) {}
        public void updateBlob(String s, InputStream x, long l) {}
        public void updateClob(int c, Reader x, long l) {}
        public void updateClob(String s, Reader x, long l) {}
        public void updateNClob(int c, Reader x, long l) {}
        public void updateNClob(String s, Reader x, long l) {}
        public void updateNCharacterStream(int c, Reader x) {}
        public void updateNCharacterStream(String s, Reader x) {}
        public void updateAsciiStream(int c, InputStream x) {}
        public void updateBinaryStream(int c, InputStream x) {}
        public void updateCharacterStream(int c, Reader x) {}
        public void updateAsciiStream(String s, InputStream x) {}
        public void updateBinaryStream(String s, InputStream x) {}
        public void updateCharacterStream(String s, Reader x) {}
        public void updateBlob(int c, InputStream x) {}
        public void updateBlob(String s, InputStream x) {}
        public void updateClob(int c, Reader x) {}
        public void updateClob(String s, Reader x) {}
        public void updateNClob(int c, Reader x) {}
        public void updateNClob(String s, Reader x) {}
        public <T> T getObject(int c, Class<T> type) { return null; }
        public <T> T getObject(String s, Class<T> type) { return null; }
        public <T> T unwrap(Class<T> iface) { return null; }
        public boolean isWrapperFor(Class<?> iface) { return false; }
    }

    static class FakeStatement implements Statement {
        private final Connection conn;
        private ResultSet rs;
        FakeStatement(Connection conn) { this.conn = conn; }
        public boolean execute(String sql) { rs = new FakeResultSet(); return true; }
        public ResultSet executeQuery(String sql) { rs = new FakeResultSet(); return rs; }
        public int executeUpdate(String sql) { return 0; }
        public void close() {}
        public int getMaxFieldSize() { return 0; }
        public void setMaxFieldSize(int m) {}
        public int getMaxRows() { return 0; }
        public void setMaxRows(int m) {}
        public void setEscapeProcessing(boolean e) {}
        public int getQueryTimeout() { return 0; }
        public void setQueryTimeout(int s) {}
        public void cancel() {}
        public SQLWarning getWarnings() { return null; }
        public void clearWarnings() {}
        public void setCursorName(String n) {}
        public ResultSet getResultSet() { return rs; }
        public int getUpdateCount() { return -1; }
        public boolean getMoreResults() { return false; }
        public void setFetchDirection(int d) {}
        public int getFetchDirection() { return ResultSet.FETCH_FORWARD; }
        public void setFetchSize(int r) {}
        public int getFetchSize() { return 0; }
        public int getResultSetConcurrency() { return ResultSet.CONCUR_READ_ONLY; }
        public int getResultSetType() { return ResultSet.TYPE_FORWARD_ONLY; }
        public void addBatch(String s) {}
        public void clearBatch() {}
        public int[] executeBatch() { return new int[0]; }
        public Connection getConnection() { return conn; }
        public boolean getMoreResults(int c) { return false; }
        public ResultSet getGeneratedKeys() { return null; }
        public int executeUpdate(String s, int a) { return 0; }
        public int executeUpdate(String s, int[] c) { return 0; }
        public int executeUpdate(String s, String[] c) { return 0; }
        public boolean execute(String s, int a) { return false; }
        public boolean execute(String s, int[] c) { return false; }
        public boolean execute(String s, String[] c) { return false; }
        public int getResultSetHoldability() { return 0; }
        public boolean isClosed() { return false; }
        public void setPoolable(boolean p) {}
        public boolean isPoolable() { return false; }
        public void closeOnCompletion() {}
        public boolean isCloseOnCompletion() { return false; }
        public <T> T unwrap(Class<T> iface) { return null; }
        public boolean isWrapperFor(Class<?> iface) { return false; }
    }

    static class TrackingConnection implements Connection {
        private final String tag;
        private final String url;
        private boolean autoCommit = true;
        private boolean readOnly = false;
        private int txIsolation = Connection.TRANSACTION_REPEATABLE_READ;
        private boolean closed = false;

        TrackingConnection(String tag, String url) {
            this.tag = tag;
            this.url = url;
        }
        public boolean getAutoCommit() { return autoCommit; }
        public void setAutoCommit(boolean ac) {
            EVENTS.add(tag + ":setAutoCommit(" + ac + ")");
            this.autoCommit = ac;
        }
        public boolean isReadOnly() { return readOnly; }
        public void setReadOnly(boolean ro) {
            EVENTS.add(tag + ":setReadOnly(" + ro + ")");
            this.readOnly = ro;
        }
        public int getTransactionIsolation() { return txIsolation; }
        public void setTransactionIsolation(int level) {
            EVENTS.add(tag + ":setTransactionIsolation(" + level + ")");
            this.txIsolation = level;
        }
        public void rollback() { EVENTS.add(tag + ":rollback"); }
        public void commit() { EVENTS.add(tag + ":commit"); }
        public void close() { EVENTS.add(tag + ":close"); this.closed = true; }
        public boolean isClosed() { return closed; }
        public boolean isValid(int timeout) { return !closed; }
        public Statement createStatement() { return new FakeStatement(this); }
        public DatabaseMetaData getMetaData() { return new FakeMetaData(url, this); }
        public PreparedStatement prepareStatement(String sql) { return null; }
        public CallableStatement prepareCall(String sql) { return null; }
        public String nativeSQL(String sql) { return sql; }
        public void setCatalog(String c) {}
        public String getCatalog() { return "appdb"; }
        public SQLWarning getWarnings() { return null; }
        public void clearWarnings() {}
        public Statement createStatement(int a, int b) { return createStatement(); }
        public PreparedStatement prepareStatement(String s, int a, int b) { return null; }
        public CallableStatement prepareCall(String s, int a, int b) { return null; }
        public Map<String, Class<?>> getTypeMap() { return Collections.emptyMap(); }
        public void setTypeMap(Map<String, Class<?>> map) {}
        public void setHoldability(int h) {}
        public int getHoldability() { return 0; }
        public Savepoint setSavepoint() { return null; }
        public Savepoint setSavepoint(String name) { return null; }
        public void rollback(Savepoint sp) {}
        public void releaseSavepoint(Savepoint sp) {}
        public Statement createStatement(int a, int b, int c) { return createStatement(); }
        public PreparedStatement prepareStatement(String s, int a, int b, int c) { return null; }
        public CallableStatement prepareCall(String s, int a, int b, int c) { return null; }
        public PreparedStatement prepareStatement(String s, int a) { return null; }
        public PreparedStatement prepareStatement(String s, int[] a) { return null; }
        public PreparedStatement prepareStatement(String s, String[] a) { return null; }
        public Clob createClob() { return null; }
        public Blob createBlob() { return null; }
        public NClob createNClob() { return null; }
        public SQLXML createSQLXML() { return null; }
        public Array createArrayOf(String t, Object[] e) { return null; }
        public Struct createStruct(String t, Object[] a) { return null; }
        public void setClientInfo(String n, String v) {}
        public void setClientInfo(Properties p) {}
        public String getClientInfo(String n) { return null; }
        public Properties getClientInfo() { return new Properties(); }
        public void setSchema(String s) {}
        public String getSchema() { return null; }
        public void abort(Executor e) {}
        public void setNetworkTimeout(Executor e, int ms) {}
        public int getNetworkTimeout() { return 0; }
        public <T> T unwrap(Class<T> iface) { return null; }
        public boolean isWrapperFor(Class<?> iface) { return false; }
    }

    public static class MockPoolDataSource implements DataSource {
        private final String tag;
        private final String jdbcUrl;
        private final String username;
        private final String password;
        private final String driverClassName;
        private final Properties connectProperties = new Properties();

        public MockPoolDataSource(String tag, String jdbcUrl, String username, String password, String driverClassName) {
            this.tag = tag;
            this.jdbcUrl = jdbcUrl;
            this.username = username;
            this.password = password;
            this.driverClassName = driverClassName;
        }
        public String getJdbcUrl() { return jdbcUrl; }
        public String getUsername() { return username; }
        public String getPassword() { return password; }
        public String getDriverClassName() { return driverClassName; }
        public Properties getConnectProperties() { return connectProperties; }
        public Connection getConnection() throws SQLException { return new TrackingConnection(tag, jdbcUrl); }
        public Connection getConnection(String u, String p) throws SQLException { return getConnection(); }
        public PrintWriter getLogWriter() { return null; }
        public void setLogWriter(PrintWriter out) {}
        public void setLoginTimeout(int seconds) {}
        public int getLoginTimeout() { return 0; }
        public java.util.logging.Logger getParentLogger() { return null; }
        public <T> T unwrap(Class<T> iface) { return null; }
        public boolean isWrapperFor(Class<?> iface) { return false; }
    }

    public static class SingleConnectionPoolDataSource extends MockPoolDataSource {
        private final Semaphore sem = new Semaphore(1);
        private final String tag;
        private final String jdbcUrl;

        public SingleConnectionPoolDataSource(String tag, String jdbcUrl, String username, String password, String driverClassName) {
            super(tag, jdbcUrl, username, password, driverClassName);
            this.tag = tag;
            this.jdbcUrl = jdbcUrl;
        }

        public Connection getConnection() throws SQLException {
            return getConnectionWithTimeout(5000L);
        }

        public Connection getConnectionWithTimeout(long timeoutMs) throws SQLException {
            try {
                if (!sem.tryAcquire(timeoutMs, TimeUnit.MILLISECONDS)) {
                    throw new SQLException("single-connection pool timeout after " + timeoutMs + "ms");
                }
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                throw new SQLException("interrupted waiting for pool connection");
            }
            return new TrackingConnection(tag, jdbcUrl) {
                private boolean released = false;
                public synchronized void close() {
                    super.close();
                    if (!released) {
                        released = true;
                        sem.release();
                    }
                }
            };
        }
    }

    static class MockEnv implements ConfigurableEnvironment {
        private final List<PropertySource> sources = new ArrayList<PropertySource>();
        private final Map<String, String> flat = new LinkedHashMap<String, String>();
        void addSource(PropertySource ps, Map<String, String> vals) {
            sources.add(ps);
            flat.putAll(vals);
        }
        public List getPropertySources() { return sources; }
        public String getProperty(String key) { return flat.get(key); }
    }

    static class MockPropSource implements PropertySource {
        private final String name;
        private final Map<String, String> props;
        MockPropSource(String name, Map<String, String> props) { this.name = name; this.props = props; }
        public String getName() { return name; }
        public Object getProperty(String name) { return props.get(name); }
        public String[] getPropertyNames() { return props.keySet().toArray(new String[0]); }
    }

    static class MockAppCtx implements ApplicationContext {
        private final String id;
        private final String appName;
        private final Map<String, Object> beans = new LinkedHashMap<String, Object>();
        private final MockEnv env = new MockEnv();
        MockAppCtx(String id, String appName) { this.id = id; this.appName = appName; }
        void putBean(String name, Object bean) { beans.put(name, bean); }
        MockEnv env() { return env; }
        public String getId() { return id; }
        public String getApplicationName() { return appName; }
        public ApplicationContext getParent() { return null; }
        public Object getEnvironment() { return env; }
        public Map getBeansOfType(Class type, boolean includeNonSingletons, boolean allowEagerInit) {
            Map<String, Object> out = new LinkedHashMap<String, Object>();
            for (Map.Entry<String, Object> e : beans.entrySet()) {
                if (type.isInstance(e.getValue())) {
                    out.put(e.getKey(), e.getValue());
                }
            }
            return out;
        }
    }

    private static String decodeJsonPayload(Map out) throws Exception {
        Object rjObj = out.get("rj");
        byte[] raw = (byte[]) rjObj;
        if ("g".equals(String.valueOf(out.get("z")))) {
            GZIPInputStream gis = new GZIPInputStream(new ByteArrayInputStream(raw));
            byte[] buf = new byte[4096];
            java.io.ByteArrayOutputStream baos = new java.io.ByteArrayOutputStream();
            int n;
            while ((n = gis.read(buf)) > 0) baos.write(buf, 0, n);
            raw = baos.toByteArray();
        }
        return new String(raw, StandardCharsets.UTF_8);
    }

    @SuppressWarnings("unchecked")
    public static void main(String[] args) throws Exception {
        String buildDir = args[0];
        String inspClassName = args[1];
        String mgrClassName = args[2];

        // 1. Setup embedded Spring Boot ApplicationShutdownHook with active + closed contexts
        MockAppCtx activeCtx = new MockAppCtx("boot-main", "/api");
        MockPoolDataSource primaryPool = new MockPoolDataSource(
            "pool1", "jdbc:mysql://10.9.8.7:3306/appdb", "appuser", "", "com.mysql.cj.jdbc.Driver");
        MockPoolDataSource druidTwoArgPool = new MockPoolDataSource(
            "druid2", "jdbc:mysql://10.9.8.8:3306/druiddb", "druid_u", "DRUID_KEYED_CIPHER_AAAA1111BBBB2222CCCC3333DDDD4444", "com.mysql.cj.jdbc.Driver");
        druidTwoArgPool.getConnectProperties().setProperty("config.decrypt", "true");
        druidTwoArgPool.getConnectProperties().setProperty("config.decrypt.key", "PUBKEY_CUSTOM_999");
        MockPoolDataSource outsideSqlitePool = new MockPoolDataSource(
            "sqlite_outside", "jdbc:sqlite:/etc/forbidden.sqlite", "", "", "org.sqlite.JDBC");
        MockPoolDataSource hiddenUrlOutsidePool = new MockPoolDataSource(
            "sqlite_hidden", "", "", "", "org.sqlite.JDBC") {
            public String getJdbcUrl() { return ""; }
            public Connection getConnection() {
                return new TrackingConnection("sqlite_hidden", "jdbc:sqlite:/etc/forbidden2.sqlite");
            }
        };

        SingleConnectionPoolDataSource singlePool = new SingleConnectionPoolDataSource(
            "single1", "jdbc:mysql://10.9.8.11:3306/singledb", "su", "", "com.mysql.cj.jdbc.Driver");
        MockPoolDataSource h2InitEvilPool = new MockPoolDataSource(
            "h2_init_evil", "jdbc:h2:mem:test;INIT=RUNSCRIPT FROM '/etc/passwd'", "sa", "", "org.h2.Driver");
        MockPoolDataSource h2InitEscapedEvilPool = new MockPoolDataSource(
            "h2_init_escaped", "jdbc:h2:mem:test;INIT=CREATE TABLE t(id INT)\\;RUNSCRIPT FROM '/etc/passwd'", "sa", "", "org.h2.Driver");
        MockPoolDataSource h2InitSafePool = new MockPoolDataSource(
            "h2_init_safe", "jdbc:h2:mem:test;INIT=CREATE TABLE t(id INT)", "sa", "", "org.h2.Driver");

        activeCtx.putBean("primaryDataSource", primaryPool);
        activeCtx.putBean("druidTwoArgDataSource", druidTwoArgPool);
        activeCtx.putBean("outsideSqliteDataSource", outsideSqlitePool);
        activeCtx.putBean("hiddenUrlOutsideDataSource", hiddenUrlOutsidePool);
        activeCtx.putBean("singlePoolDataSource", singlePool);
        activeCtx.putBean("h2InitEvilDataSource", h2InitEvilPool);
        activeCtx.putBean("h2InitEscapedEvilDataSource", h2InitEscapedEvilPool);
        activeCtx.putBean("h2InitSafeDataSource", h2InitSafePool);
        activeCtx.putBean("jasyptStringEncryptor", new StringEncryptor() {
            public String encrypt(String m) { return m; }
            public String decrypt(String enc) {
                if ("CIPHER_JASYPT_123".equals(enc)) return "JasyptPlainSecret#77";
                return null;
            }
        });

        Map<String, String> jasyptProps = new LinkedHashMap<String, String>();
        jasyptProps.put("spring.datasource.jasyptdemo.url", "jdbc:postgresql://10.9.8.9:5432/jasyptdb");
        jasyptProps.put("spring.datasource.jasyptdemo.username", "juser");
        jasyptProps.put("spring.datasource.jasyptdemo.password", "ENC(CIPHER_JASYPT_123)");
        jasyptProps.put("spring.datasource.druid1.url", "jdbc:postgresql://10.9.8.10:5432/druid1db");
        jasyptProps.put("spring.datasource.druid1.username", "d1user");
        jasyptProps.put("spring.datasource.druid1.password", "DRUID_DEFAULT_CIPHER_AAAA1111BBBB2222CCCC3333DDDD4444");
        activeCtx.env().addSource(new MockPropSource("applicationConfig", jasyptProps), jasyptProps);

        MockAppCtx closedCtx = new MockAppCtx("boot-closed", "/closed");
        closedCtx.putBean("closedDataSource", new MockPoolDataSource(
            "closed", "jdbc:mysql://10.9.8.99:3306/closeddb", "u", "p", "com.mysql.cj.jdbc.Driver"));

        SpringApplicationShutdownHook hook = new SpringApplicationShutdownHook();
        hook.contexts.add(activeCtx);
        hook.contexts.add(closedCtx);
        hook.closedContexts.add(closedCtx);

        Class ashCls = Class.forName("java.lang.ApplicationShutdownHooks");
        Field hooksField = ashCls.getDeclaredField("hooks");
        hooksField.setAccessible(true);
        Map hooksMap = (Map) hooksField.get(null);
        hooksMap.put(hook, hook);

        try {
            // 2. Load DbInspectorPlugin and DbManagerPlugin in separate isolated URLClassLoaders
            URL[] urls = new URL[]{new File(buildDir).toURI().toURL()};
            URLClassLoader inspCl = new URLClassLoader(urls, BorrowHarness.class.getClassLoader());
            URLClassLoader mgrCl = new URLClassLoader(urls, BorrowHarness.class.getClassLoader());
            Object inspPlugin = Class.forName(inspClassName, true, inspCl).newInstance();
            Object mgrPlugin = Class.forName(mgrClassName, true, mgrCl).newInstance();

            // 3. Run DbInspectorPlugin inspect
            Map inspArgs = new LinkedHashMap();
            inspArgs.put("a", "inspect");
            Map inspOut = new LinkedHashMap();
            if (!inspPlugin.equals(new Object[]{"exec", inspArgs, inspOut})) {
                throw new AssertionError("DbInspectorPlugin rejected exec");
            }
            if (!Boolean.TRUE.equals(inspOut.get("ok"))) {
                throw new AssertionError("DbInspectorPlugin failed: " + inspOut);
            }
            String inspJson = decodeJsonPayload(inspOut);
            if (inspJson.indexOf("closeddb") >= 0) {
                throw new AssertionError("closedContext leaked into inspection: " + inspJson);
            }
            if (inspJson.indexOf("JasyptPlainSecret#77") < 0 || inspJson.indexOf("\"decrypted_via\":\"jasypt\"") < 0 || inspJson.indexOf("ENC(CIPHER_JASYPT_123)") < 0) {
                throw new AssertionError("Jasypt decryption/metadata missing in: " + inspJson);
            }
            if (inspJson.indexOf("DruidTwoArgPlain!99") < 0 || inspJson.indexOf("\"decrypted_via\":\"druid_config_tools\"") < 0) {
                throw new AssertionError("Druid 2-arg decryption missing in: " + inspJson);
            }
            if (inspJson.indexOf("DruidSingleArgPlain#2026") < 0) {
                throw new AssertionError("Druid 1-arg decryption missing in: " + inspJson);
            }
            if (inspJson.indexOf("\"bean_name\":\"primaryDataSource\"") < 0 || inspJson.indexOf("\"borrowable\":true") < 0) {
                throw new AssertionError("primaryDataSource pool_locator missing in: " + inspJson);
            }

            // 4. Borrow primaryDataSource via DbManagerPlugin in isolated ClassLoader (read_only=true)
            String primaryHash = Integer.toHexString(System.identityHashCode(primaryPool));
            Map locMap = new LinkedHashMap();
            locMap.put("source_type", "spring_bean");
            locMap.put("context_label", "embedded-springboot:/api");
            locMap.put("bean_name", "primaryDataSource");
            locMap.put("pool_class", primaryPool.getClass().getName());
            locMap.put("jdbc_url", "jdbc:mysql://10.9.8.7:3306/appdb");
            locMap.put("driver_class", "com.mysql.cj.jdbc.Driver");
            locMap.put("identity_hash", primaryHash);

            Map connSpec = new LinkedHashMap();
            connSpec.put("engine", "mysql");
            connSpec.put("borrow_from_pool", Boolean.TRUE);
            connSpec.put("read_only", Boolean.TRUE);
            connSpec.put("pool_locator", locMap);

            Map openArgs = new LinkedHashMap();
            openArgs.put("a", "open");
            openArgs.put("ro", Boolean.TRUE);
            openArgs.put("c", connSpec);
            Map openOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", openArgs, openOut});
            if (!"1".equals(String.valueOf(openOut.get("ok")))) {
                throw new AssertionError("DbManagerPlugin open borrow failed: " + openOut);
            }
            String sid = String.valueOf(openOut.get("sid"));
            String openJson = decodeJsonPayload(openOut);
            if (openJson.indexOf("\"borrowed_from_pool\":true") < 0 || openJson.indexOf("\"read_only\":true") < 0) {
                throw new AssertionError("openJson missing borrowed/read_only flags: " + openJson);
            }
            if (!EVENTS.contains("pool1:setReadOnly(true)") || !EVENTS.contains("pool1:setAutoCommit(false)")) {
                throw new AssertionError("expected read_only + non-autocommit setup on borrowed connection, got: " + EVENTS);
            }

            // 5. Execute SELECT query on borrowed session
            Map qArgs = new LinkedHashMap();
            qArgs.put("a", "query");
            qArgs.put("sid", sid);
            qArgs.put("q", "SELECT 1, 'ok'");
            Map qOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", qArgs, qOut});
            if (!"1".equals(String.valueOf(qOut.get("ok")))) {
                throw new AssertionError("query on borrowed session failed: " + qOut);
            }
            String qJson = decodeJsonPayload(qOut);
            if (qJson.indexOf("pool_borrowed_ok") < 0) {
                throw new AssertionError("unexpected query json: " + qJson);
            }

            // 6. Close borrowed session and verify rollback -> restore -> close sequence
            EVENTS.clear();
            Map closeArgs = new LinkedHashMap();
            closeArgs.put("a", "close");
            closeArgs.put("sid", sid);
            Map closeOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", closeArgs, closeOut});
            if (!"1".equals(String.valueOf(closeOut.get("ok")))) {
                throw new AssertionError("close borrowed session failed: " + closeOut);
            }
            List<String> expectedSeq = Arrays.asList(
                "pool1:rollback",
                "pool1:setAutoCommit(true)",
                "pool1:setReadOnly(false)",
                "pool1:close"
            );
            if (!EVENTS.equals(expectedSeq)) {
                throw new AssertionError("unexpected return sequence: got=" + EVENTS + " want=" + expectedSeq);
            }

            // 7a. Verify allowed_roots allows network JDBC pool (mysql://) while blocking local file pools outside allowed_roots
            EVENTS.clear();
            Map allowedNetArgs = new LinkedHashMap();
            allowedNetArgs.put("a", "test");
            allowedNetArgs.put("c", connSpec);
            allowedNetArgs.put("allowed_roots", Collections.singletonList("/var/sandbox"));
            Map allowedNetOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", allowedNetArgs, allowedNetOut});
            if (!"1".equals(String.valueOf(allowedNetOut.get("ok")))) {
                throw new AssertionError("expected network JDBC URL to be allowed under allowed_roots, got: " + allowedNetOut);
            }
            if (!EVENTS.contains("pool1:close")) {
                throw new AssertionError("expected test borrow on network pool to return connection, got: " + EVENTS);
            }

            // 7b. Verify allowed_roots blocks borrowing outsideSqliteDataSource before calling ds.getConnection()
            EVENTS.clear();
            Map outsideLoc = new LinkedHashMap();
            outsideLoc.put("source_type", "spring_bean");
            outsideLoc.put("bean_name", "outsideSqliteDataSource");
            outsideLoc.put("pool_class", outsideSqlitePool.getClass().getName());
            Map outsideSpec = new LinkedHashMap();
            outsideSpec.put("engine", "sqlite");
            outsideSpec.put("borrow_from_pool", Boolean.TRUE);
            outsideSpec.put("pool_locator", outsideLoc);

            Map deniedArgs = new LinkedHashMap();
            deniedArgs.put("a", "open");
            deniedArgs.put("c", outsideSpec);
            deniedArgs.put("allowed_roots", Collections.singletonList("/var/sandbox"));
            Map deniedOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", deniedArgs, deniedOut});
            if (!"0".equals(String.valueOf(deniedOut.get("ok")))
                || !"path_outside_allowed_roots".equals(String.valueOf(deniedOut.get("error_code")))) {
                throw new AssertionError("expected path_outside_allowed_roots denial, got: " + deniedOut);
            }
            if (!EVENTS.isEmpty()) {
                throw new AssertionError("expected pre-borrow allowed_roots rejection without opening connection, got: " + EVENTS);
            }

            // 7b. Verify allowed_roots blocks borrowing via conn.getMetaData().getURL() and returns/closes the connection
            EVENTS.clear();
            Map hiddenLoc = new LinkedHashMap();
            hiddenLoc.put("source_type", "spring_bean");
            hiddenLoc.put("bean_name", "hiddenUrlOutsideDataSource");
            hiddenLoc.put("pool_class", hiddenUrlOutsidePool.getClass().getName());
            hiddenLoc.put("identity_hash", Integer.toHexString(System.identityHashCode(hiddenUrlOutsidePool)));
            Map hiddenSpec = new LinkedHashMap();
            hiddenSpec.put("engine", "sqlite");
            hiddenSpec.put("borrow_from_pool", Boolean.TRUE);
            hiddenSpec.put("pool_locator", hiddenLoc);

            Map deniedArgs2 = new LinkedHashMap();
            deniedArgs2.put("a", "open");
            deniedArgs2.put("c", hiddenSpec);
            deniedArgs2.put("allowed_roots", Collections.singletonList("/var/sandbox"));
            Map deniedOut2 = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", deniedArgs2, deniedOut2});
            if (!"0".equals(String.valueOf(deniedOut2.get("ok")))
                || !"path_outside_allowed_roots".equals(String.valueOf(deniedOut2.get("error_code")))) {
                throw new AssertionError("expected metadata path_outside_allowed_roots denial, got: " + deniedOut2);
            }
            if (!EVENTS.contains("sqlite_hidden:close")) {
                throw new AssertionError("denied borrowed connection was not returned/closed: " + EVENTS);
            }

            // 8. Verify short borrow idle timeout evicts & safely returns connection
            EVENTS.clear();
            Map idleSpec = new LinkedHashMap(connSpec);
            idleSpec.put("borrow_idle_ms", "80");
            Map idleOpenArgs = new LinkedHashMap();
            idleOpenArgs.put("a", "open");
            idleOpenArgs.put("ro", Boolean.TRUE);
            idleOpenArgs.put("c", idleSpec);
            Map idleOpenOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", idleOpenArgs, idleOpenOut});
            if (!"1".equals(String.valueOf(idleOpenOut.get("ok")))) {
                throw new AssertionError("idle open failed: " + idleOpenOut);
            }
            String idleSid = String.valueOf(idleOpenOut.get("sid"));
            EVENTS.clear();
            Thread.sleep(200);
            Map pingArgs = new LinkedHashMap();
            pingArgs.put("a", "ping");
            pingArgs.put("sid", idleSid);
            Map pingOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", pingArgs, pingOut});
            if (!"0".equals(String.valueOf(pingOut.get("ok")))
                || !"session_not_found".equals(String.valueOf(pingOut.get("error_code")))) {
                throw new AssertionError("expected expired borrowed session to be evicted: " + pingOut);
            }
            synchronized (EVENTS) {
                if (!EVENTS.equals(expectedSeq)) {
                    throw new AssertionError("idle eviction return sequence mismatch: got=" + EVENTS + " want=" + expectedSeq);
                }
            }

            // 9. Active background reaper on maxPoolSize=1 with ZERO subsequent DbManagerPlugin calls
            EVENTS.clear();
            Map singleLoc = new LinkedHashMap();
            singleLoc.put("source_type", "spring_bean");
            singleLoc.put("bean_name", "singlePoolDataSource");
            singleLoc.put("pool_class", singlePool.getClass().getName());
            singleLoc.put("identity_hash", Integer.toHexString(System.identityHashCode(singlePool)));
            singleLoc.put("jdbc_url", "jdbc:mysql://10.9.8.11:3306/singledb");
            Map singleSpec = new LinkedHashMap();
            singleSpec.put("engine", "mysql");
            singleSpec.put("borrow_from_pool", Boolean.TRUE);
            singleSpec.put("borrow_idle_ms", "80");
            singleSpec.put("pool_locator", singleLoc);

            Map singleOpenArgs = new LinkedHashMap();
            singleOpenArgs.put("a", "open");
            singleOpenArgs.put("ro", Boolean.TRUE);
            singleOpenArgs.put("c", singleSpec);
            Map singleOpenOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", singleOpenArgs, singleOpenOut});
            if (!"1".equals(String.valueOf(singleOpenOut.get("ok")))) {
                throw new AssertionError("singlePool borrow open failed: " + singleOpenOut);
            }
            // Wait 300ms WITHOUT invoking any DbManagerPlugin call; daemon reaper must return the connection.
            Thread.sleep(300);
            Connection bizConn = singlePool.getConnectionWithTimeout(200);
            List<String> expectedSingleSeq = Arrays.asList(
                "single1:setReadOnly(true)",
                "single1:setAutoCommit(false)",
                "single1:rollback",
                "single1:setAutoCommit(true)",
                "single1:setReadOnly(false)",
                "single1:close"
            );
            synchronized (EVENTS) {
                if (!EVENTS.equals(expectedSingleSeq)) {
                    throw new AssertionError("background reaper return sequence mismatch: got=" + EVENTS + " want=" + expectedSingleSeq);
                }
            }
            bizConn.close();

            // 10. Verify H2 mem: + INIT=RUNSCRIPT FROM '/etc/passwd' (and \;RUNSCRIPT) are rejected by allowed_roots
            EVENTS.clear();
            Map h2EvilLoc = new LinkedHashMap();
            h2EvilLoc.put("source_type", "spring_bean");
            h2EvilLoc.put("bean_name", "h2InitEvilDataSource");
            h2EvilLoc.put("pool_class", h2InitEvilPool.getClass().getName());
            h2EvilLoc.put("jdbc_url", "jdbc:h2:mem:test;INIT=RUNSCRIPT FROM '/etc/passwd'");
            Map h2EvilSpec = new LinkedHashMap();
            h2EvilSpec.put("engine", "generic");
            h2EvilSpec.put("borrow_from_pool", Boolean.TRUE);
            h2EvilSpec.put("pool_locator", h2EvilLoc);
            Map h2EvilArgs = new LinkedHashMap();
            h2EvilArgs.put("a", "open");
            h2EvilArgs.put("c", h2EvilSpec);
            h2EvilArgs.put("allowed_roots", Collections.singletonList("/var/sandbox"));
            Map h2EvilOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", h2EvilArgs, h2EvilOut});
            if (!"0".equals(String.valueOf(h2EvilOut.get("ok")))
                || !"path_outside_allowed_roots".equals(String.valueOf(h2EvilOut.get("error_code")))) {
                throw new AssertionError("expected path_outside_allowed_roots for H2 INIT=RUNSCRIPT, got: " + h2EvilOut);
            }
            if (!EVENTS.isEmpty()) {
                throw new AssertionError("expected H2 INIT=RUNSCRIPT rejection before borrowing, got: " + EVENTS);
            }

            // Also verify escaped \;RUNSCRIPT without jdbc_url hint in pool_locator (checked via ds.getJdbcUrl())
            Map h2EscLoc = new LinkedHashMap();
            h2EscLoc.put("source_type", "spring_bean");
            h2EscLoc.put("bean_name", "h2InitEscapedEvilDataSource");
            h2EscLoc.put("pool_class", h2InitEscapedEvilPool.getClass().getName());
            Map h2EscSpec = new LinkedHashMap();
            h2EscSpec.put("engine", "generic");
            h2EscSpec.put("borrow_from_pool", Boolean.TRUE);
            h2EscSpec.put("pool_locator", h2EscLoc);
            Map h2EscArgs = new LinkedHashMap();
            h2EscArgs.put("a", "open");
            h2EscArgs.put("c", h2EscSpec);
            h2EscArgs.put("allowed_roots", Collections.singletonList("/var/sandbox"));
            Map h2EscOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", h2EscArgs, h2EscOut});
            if (!"0".equals(String.valueOf(h2EscOut.get("ok")))
                || !"path_outside_allowed_roots".equals(String.valueOf(h2EscOut.get("error_code")))) {
                throw new AssertionError("expected path_outside_allowed_roots for H2 escaped INIT=RUNSCRIPT, got: " + h2EscOut);
            }

            // Safe H2 mem: + DDL INIT=CREATE TABLE must still be allowed
            Map h2SafeLoc = new LinkedHashMap();
            h2SafeLoc.put("source_type", "spring_bean");
            h2SafeLoc.put("bean_name", "h2InitSafeDataSource");
            h2SafeLoc.put("pool_class", h2InitSafePool.getClass().getName());
            h2SafeLoc.put("jdbc_url", "jdbc:h2:mem:test;INIT=CREATE TABLE t(id INT)");
            Map h2SafeSpec = new LinkedHashMap();
            h2SafeSpec.put("engine", "generic");
            h2SafeSpec.put("borrow_from_pool", Boolean.TRUE);
            h2SafeSpec.put("pool_locator", h2SafeLoc);
            Map h2SafeArgs = new LinkedHashMap();
            h2SafeArgs.put("a", "test");
            h2SafeArgs.put("c", h2SafeSpec);
            h2SafeArgs.put("allowed_roots", Collections.singletonList("/var/sandbox"));
            Map h2SafeOut = new LinkedHashMap();
            mgrPlugin.equals(new Object[]{"exec", h2SafeArgs, h2SafeOut});
            if (!"1".equals(String.valueOf(h2SafeOut.get("ok")))) {
                throw new AssertionError("expected safe H2 mem INIT=CREATE TABLE to succeed under allowed_roots, got: " + h2SafeOut);
            }

            System.out.println("BORROW_JVM_OK");
        } finally {
            hooksMap.remove(hook);
        }
    }
}
`)

	// Compile harness with javac8
	harnessClassesDir := filepath.Join(buildDir, "harness_classes")
	if err := os.MkdirAll(harnessClassesDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	var harnessJavaFiles []string
	if err := filepath.WalkDir(harnessDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".java") {
			harnessJavaFiles = append(harnessJavaFiles, path)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk harness: %v", err)
	}
	javacArgs := append([]string{"-d", harnessClassesDir}, harnessJavaFiles...)
	if out, err := exec.Command(javac8, javacArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile test harness failed: %v\n%s", err, string(out))
	}

	// Execute real JVM verification
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, java8, "-cp", harnessClassesDir, "test.BorrowHarness", buildDir, inspFQCN, mgrFQCN)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("BorrowHarness JVM execution failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "BORROW_JVM_OK") {
		t.Fatalf("unexpected BorrowHarness output:\n%s", string(out))
	}
}

func findJDK8Tools(t *testing.T) (string, string) {
	t.Helper()
	javacName, javaName := "javac", "java"
	if runtime.GOOS == "windows" {
		javacName, javaName = "javac.exe", "java.exe"
	}
	candidates := []string{
		strings.TrimSpace(os.Getenv("JDK8_HOME")),
		"/Library/Java/JavaVirtualMachines/jdk-1.8.jdk/Contents/Home",
		"/Library/Java/JavaVirtualMachines/zulu-8.jdk/Contents/Home",
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home", "-v", "1.8", "--failfast").Output(); err == nil {
			candidates = append(candidates, strings.TrimSpace(string(out)))
		}
	}
	for _, home := range candidates {
		if home == "" {
			continue
		}
		jc := filepath.Join(home, "bin", javacName)
		jv := filepath.Join(home, "bin", javaName)
		if _, err := os.Stat(jc); err != nil {
			continue
		}
		if _, err := os.Stat(jv); err != nil {
			continue
		}
		if verOut, verErr := exec.Command(jc, "-version").CombinedOutput(); verErr == nil && strings.Contains(string(verOut), "1.8.") {
			return jc, jv
		}
	}
	return "", ""
}

func findRepoRootFromDBManager(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func compileJava15Plugin(t *testing.T, javac8, srcPath, outDir, className string) {
	t.Helper()
	stage := filepath.Join(t.TempDir(), className)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	out, err := exec.Command(javac8, "-g:none", "-source", "1.5", "-target", "1.5", "-d", stage, srcPath).CombinedOutput()
	if err != nil {
		t.Fatalf("javac -source 1.5 -target 1.5 %s failed: %v\n%s", srcPath, err, string(out))
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", stage, err)
	}
	if len(entries) != 1 || entries[0].Name() != className+".class" {
		t.Fatalf("%s must compile to single %s.class without $ inner classes, got %v", srcPath, className, entries)
	}
	raw, err := os.ReadFile(filepath.Join(stage, className+".class"))
	if err != nil {
		t.Fatalf("ReadFile(%s.class): %v", className, err)
	}
	if len(raw) > 262144 {
		t.Fatalf("%s.class size = %d exceeds 262144 byte limit", className, len(raw))
	}
	if len(raw) < 8 || binary.BigEndian.Uint32(raw[0:4]) != 0xCAFEBABE || binary.BigEndian.Uint16(raw[6:8]) != 49 {
		t.Fatalf("%s.class is not Java 1.5 bytecode major 49.0", className)
	}
	if err := os.WriteFile(filepath.Join(outDir, className+".class"), raw, 0o600); err != nil {
		t.Fatalf("WriteFile(%s.class): %v", className, err)
	}
}

func writeHarnessFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", path, err)
	}
	if err := os.WriteFile(path, []byte(strings.TrimLeft(content, "\n")), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

func TestPoolLocatorErrorClassificationPreservesAllowedRoots(t *testing.T) {
	err := ClassifyError(CodePathOutsideAllowedRoots, "borrowed DataSource file path outside allowed_roots", "", "")
	if !errors.Is(err, err) || err.Code != CodePathOutsideAllowedRoots {
		t.Fatalf("unexpected error classification: %+v", err)
	}
}
