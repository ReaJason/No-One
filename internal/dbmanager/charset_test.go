package dbmanager

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJavaMySQLCharsetNormalizationMappingsPropsAndURLOverride(t *testing.T) {
	charsetCases := map[string]string{
		"utf8mb4":  "UTF-8",
		"UTF8MB4":  "UTF-8",
		"utf8mb3":  "UTF-8",
		"utf8":     "UTF-8",
		"utf-8":    "UTF-8",
		"utf_8":    "UTF-8",
		"utf16":    "UTF-16",
		"utf16le":  "UTF-16LE",
		"utf32":    "UTF-32",
		"latin1":   "Cp1252",
		"LATIN1":   "Cp1252",
		"latin2":   "ISO-8859-2",
		"latin5":   "ISO-8859-9",
		"latin7":   "ISO-8859-13",
		"ascii":    "US-ASCII",
		"gbk":      "GBK",
		"gb2312":   "GB2312",
		"gb18030":  "GB18030",
		"big5":     "Big5",
		"sjis":     "SJIS",
		"cp932":    "MS932",
		"ujis":     "EUC_JP",
		"eucjpms":  "EUC_JP_Solaris",
		"euckr":    "EUC_KR",
		"koi8r":    "KOI8_R",
		"koi8u":    "KOI8_U",
		"tis620":   "TIS620",
		"greek":    "ISO-8859-7",
		"hebrew":   "ISO-8859-8",
		"macce":    "MacCentralEurope",
		"macroman": "MacRoman",
		"cp1251":   "Cp1251",
		"binary":   "ISO-8859-1",
		"UTF-16":   "UTF-16",
	}

	for input, want := range charsetCases {
		spec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name:     "java-mysql-" + input,
			Engine:   EngineMySQL,
			Host:     "127.0.0.1",
			Port:     3306,
			Database: "app",
			Charset:  input,
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(java, charset=%q): %v", input, err)
		}
		if got := spec.Props["characterEncoding"]; got != want {
			t.Errorf("charset=%q: props[characterEncoding] = %q, want %q", input, got, want)
		}
	}

	// Explicit Properties with MySQL charset name (both canonical and miscased keys).
	explicitPropSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "java-explicit-prop",
		Engine:   EngineMySQL,
		Host:     "127.0.0.1",
		Port:     3306,
		Database: "app",
		Properties: map[string]string{
			"characterEncoding": "utf8mb4",
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(explicit prop): %v", err)
	}
	if got := explicitPropSpec.Props["characterEncoding"]; got != "UTF-8" {
		t.Fatalf("explicit characterEncoding=utf8mb4 got %q, want UTF-8", got)
	}

	miscasedPropSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "java-miscased-prop",
		Engine:   EngineMariaDB,
		Host:     "127.0.0.1",
		Port:     3306,
		Database: "app",
		Properties: map[string]string{
			"characterencoding": "latin1",
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(miscased prop): %v", err)
	}
	if got := miscasedPropSpec.Props["characterEncoding"]; got != "Cp1252" {
		t.Fatalf("miscased characterencoding=latin1 got %q, want Cp1252", got)
	}
	if _, dup := miscasedPropSpec.Props["characterencoding"]; dup {
		t.Fatalf("expected non-canonical key characterencoding to be removed: %+v", miscasedPropSpec.Props)
	}

	// URLOverride normalization must rewrite characterEncoding while preserving multi-host & other params verbatim.
	urlCases := []struct {
		name   string
		engine string
		rawURL string
		want   string
	}{
		{
			name:   "mysql single host preserves timezone slash",
			engine: EngineMySQL,
			rawURL: "jdbc:mysql://db.local:3306/app?useSSL=false&characterEncoding=utf8mb4&serverTimezone=Asia/Shanghai",
			want:   "jdbc:mysql://db.local:3306/app?useSSL=false&characterEncoding=UTF-8&serverTimezone=Asia/Shanghai",
		},
		{
			name:   "mysql multi host and fragment",
			engine: EngineGaussDBMySQL,
			rawURL: "jdbc:mysql://h1:3306,h2:3306/app?characterencoding=UTF8MB3&useUnicode=true#frag",
			want:   "jdbc:mysql://h1:3306,h2:3306/app?characterencoding=UTF-8&useUnicode=true#frag",
		},
		{
			name:   "mariadb latin1",
			engine: EngineMariaDB,
			rawURL: "jdbc:mariadb://db.local:3306/app?characterEncoding=latin1",
			want:   "jdbc:mariadb://db.local:3306/app?characterEncoding=Cp1252",
		},
		{
			name:   "generic mysql url override",
			engine: EngineGeneric,
			rawURL: "jdbc:mysql://db.local:3306/app?characterEncoding=utf8mb4&zeroDateTimeBehavior=convertToNull",
			want:   "jdbc:mysql://db.local:3306/app?characterEncoding=UTF-8&zeroDateTimeBehavior=convertToNull",
		},
	}

	for _, tc := range urlCases {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := BuildConnectionSpec("java", ConnectionConfig{
				Name:        "java-url-" + tc.name,
				Engine:      tc.engine,
				URLOverride: tc.rawURL,
				Properties: map[string]string{
					"characterEncoding": "utf8mb4",
				},
			})
			if err != nil {
				t.Fatalf("BuildConnectionSpec: %v", err)
			}
			if spec.URL != tc.want {
				t.Fatalf("URL = %q, want %q", spec.URL, tc.want)
			}
			if got := spec.Props["characterEncoding"]; got != "UTF-8" {
				t.Fatalf("props[characterEncoding] = %q, want UTF-8", got)
			}
		})
	}

	// BorrowFromPool must preserve URLOverride verbatim for pool locator matching.
	rawPoolURL := "jdbc:mysql://db.local:3306/app?characterEncoding=utf8mb4"
	borrowSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:        "java-borrow",
		Engine:      EngineMySQL,
		URLOverride: rawPoolURL,
		Java: &JavaConnectionOptions{
			BorrowFromPool: true,
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(borrow): %v", err)
	}
	if borrowSpec.URL != rawPoolURL {
		t.Fatalf("BorrowFromPool altered URL: got %q, want %q", borrowSpec.URL, rawPoolURL)
	}
}

func TestNonJavaMySQLCharsetNormalization(t *testing.T) {
	t.Run("php normalizes UTF-8 and Java aliases in DSN, props, and override", func(t *testing.T) {
		spec, err := BuildConnectionSpec("php", ConnectionConfig{
			Name:     "php-utf8",
			Engine:   EngineMySQL,
			Host:     "127.0.0.1",
			Port:     3306,
			Database: "app",
			Charset:  "UTF-8",
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(php): %v", err)
		}
		if !strings.Contains(spec.DSN, ";charset=utf8mb4") {
			t.Fatalf("php DSN = %q, want ;charset=utf8mb4", spec.DSN)
		}
		if spec.Props["charset"] != "utf8mb4" {
			t.Fatalf("php props[charset] = %q, want utf8mb4", spec.Props["charset"])
		}

		propSpec, err := BuildConnectionSpec("php", ConnectionConfig{
			Name:     "php-prop",
			Engine:   EngineMariaDB,
			Host:     "127.0.0.1",
			Port:     3306,
			Database: "app",
			Properties: map[string]string{
				"characterEncoding": "Cp1252",
			},
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(php prop): %v", err)
		}
		if !strings.Contains(propSpec.DSN, ";charset=latin1") {
			t.Fatalf("php prop DSN = %q, want ;charset=latin1", propSpec.DSN)
		}
		if propSpec.Props["characterEncoding"] != "latin1" {
			t.Fatalf("php props[characterEncoding] = %q, want latin1", propSpec.Props["characterEncoding"])
		}

		overrideSpec, err := BuildConnectionSpec("php", ConnectionConfig{
			Name:                     "php-override",
			Engine:                   EngineMySQL,
			ConnectionStringOverride: "mysql:host=127.0.0.1;port=3306;dbname=app;charset=UTF-8",
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(php override): %v", err)
		}
		if overrideSpec.DSN != "mysql:host=127.0.0.1;port=3306;dbname=app;charset=utf8mb4" {
			t.Fatalf("php override DSN = %q", overrideSpec.DSN)
		}
	})

	t.Run("dotnet normalizes UTF-8 and Java aliases in connstr, props, and override", func(t *testing.T) {
		spec, err := BuildConnectionSpec("dotnet", ConnectionConfig{
			Name:     "dotnet-utf8",
			Engine:   EngineMySQL,
			Host:     "127.0.0.1",
			Port:     3306,
			Database: "app",
			Charset:  "UTF-8",
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(dotnet): %v", err)
		}
		if !strings.Contains(spec.ConnStr, ";CharSet=utf8mb4") {
			t.Fatalf("dotnet ConnStr = %q, want ;CharSet=utf8mb4", spec.ConnStr)
		}

		explicitPropSpec, err := BuildConnectionSpec("dotnet", ConnectionConfig{
			Name:     "dotnet-explicit-prop",
			Engine:   EngineMySQL,
			Host:     "127.0.0.1",
			Port:     3306,
			Database: "app",
			Charset:  "utf8mb4",
			Properties: map[string]string{
				"Character Set": "Cp1252",
			},
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(dotnet prop): %v", err)
		}
		if strings.Contains(explicitPropSpec.ConnStr, ";CharSet=utf8mb4") {
			t.Fatalf("dotnet ConnStr duplicated CharSet despite explicit property: %q", explicitPropSpec.ConnStr)
		}
		if !strings.Contains(explicitPropSpec.ConnStr, ";Character Set=latin1") {
			t.Fatalf("dotnet ConnStr = %q, want ;Character Set=latin1", explicitPropSpec.ConnStr)
		}

		overrideSpec, err := BuildConnectionSpec("dotnet", ConnectionConfig{
			Name:                     "dotnet-override",
			Engine:                   EngineMySQL,
			ConnectionStringOverride: `Server=127.0.0.1;Pwd="p;charset=UTF-8";CharSet=UTF-8;Database=app`,
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(dotnet override): %v", err)
		}
		want := `Server=127.0.0.1;Pwd="p;charset=UTF-8";CharSet=utf8mb4;Database=app`
		if overrideSpec.ConnStr != want {
			t.Fatalf("dotnet override ConnStr = %q, want %q", overrideSpec.ConnStr, want)
		}
	})

	t.Run("nodejs normalizes MySQL UTF-8 in props and URL override", func(t *testing.T) {
		spec, err := BuildConnectionSpec("nodejs", ConnectionConfig{
			Name:        "node-mysql-jdbc",
			Engine:      EngineMySQL,
			URLOverride: "jdbc:mysql://127.0.0.1:3306/app?characterEncoding=UTF-8",
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(nodejs): %v", err)
		}
		if spec.Props["charset"] != "utf8mb4" {
			t.Fatalf("nodejs props[charset] = %q, want utf8mb4", spec.Props["charset"])
		}

		propSpec, err := BuildConnectionSpec("nodejs", ConnectionConfig{
			Name:     "node-mysql-prop",
			Engine:   EngineMariaDB,
			Host:     "127.0.0.1",
			Port:     3306,
			Database: "app",
			Charset:  "Cp1252",
			Properties: map[string]string{
				"characterEncoding": "US-ASCII",
			},
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(nodejs prop): %v", err)
		}
		if propSpec.Props["charset"] != "latin1" {
			t.Fatalf("nodejs props[charset] = %q, want latin1", propSpec.Props["charset"])
		}
		if propSpec.Props["characterEncoding"] != "ascii" {
			t.Fatalf("nodejs props[characterEncoding] = %q, want ascii", propSpec.Props["characterEncoding"])
		}
	})
}

func TestNodePluginMySQLCollationForCharset(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	pluginPath, err := filepath.Abs(filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "node", "db_manager.js"))
	if err != nil {
		t.Fatalf("resolve plugin path: %v", err)
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const src = fs.readFileSync(process.argv[1], 'utf8');
const match = src.match(/function mysqlCollationForCharset\([\s\S]*?\n\}/);
if (!match) { throw new Error('mysqlCollationForCharset not found'); }
const fn = vm.runInNewContext('(' + match[0] + ')');
const cases = [
  ['UTF-8', 45],
  ['utf-8', 45],
  ['utf_8', 45],
  ['utf8mb4', 45],
  ['', 45],
  ['utf8', 33],
  ['utf8mb3', 33],
  ['latin1', 8],
  ['Cp1252', 8],
  ['ISO-8859-1', 8],
  ['gbk', 28],
  ['gb2312', 24],
  ['EUC_CN', 24],
  ['ascii', 11],
  ['US-ASCII', 11],
  ['binary', 63],
];
for (const [input, want] of cases) {
  const got = fn(input);
  if (got !== want) {
    throw new Error('mysqlCollationForCharset(' + JSON.stringify(input) + ') = ' + got + ', want ' + want);
  }
}
`
	cmd := exec.Command(nodeBin, "-e", script, pluginPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node collation check failed: %v\n%s", err, string(out))
	}
}

func TestJavaPluginMySQLCharsetNormalization(t *testing.T) {
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not available in PATH")
	}
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not available in PATH")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "internal", "assets", "dist", "plugins"))
	if err != nil {
		t.Fatalf("resolve plugins dir: %v", err)
	}
	tmpDir := t.TempDir()
	harnessSrc := filepath.Join(tmpDir, "CharsetHarness.java")
	javaCode := `import java.lang.reflect.Method;
import java.util.Properties;

public class CharsetHarness {
    private static void assertEq(String label, Object got, Object want) {
        if (want == null ? got != null : !want.equals(got)) {
            throw new AssertionError(label + ": got=" + got + ", want=" + want);
        }
    }

    public static void main(String[] args) throws Exception {
        Class<?> cls = Class.forName("DbManagerPlugin");
        Method m = cls.getDeclaredMethod("normalizeMySQLCharsetConfig", Properties.class, String.class, String.class);
        m.setAccessible(true);

        Properties p1 = new Properties();
        p1.setProperty("characterEncoding", "utf8mb4");
        String u1 = (String) m.invoke(null, p1, "mysql",
            "jdbc:mysql://db.local:3306/app?useSSL=false&characterEncoding=utf8mb4&serverTimezone=Asia/Shanghai");
        assertEq("u1", u1, "jdbc:mysql://db.local:3306/app?useSSL=false&characterEncoding=UTF-8&serverTimezone=Asia/Shanghai");
        assertEq("p1", p1.getProperty("characterEncoding"), "UTF-8");

        Properties p2 = new Properties();
        p2.setProperty("characterencoding", "latin1");
        String u2 = (String) m.invoke(null, p2, "mariadb",
            "jdbc:mariadb://db.local:3306/app?characterEncoding=latin1");
        assertEq("u2", u2, "jdbc:mariadb://db.local:3306/app?characterEncoding=Cp1252");
        assertEq("p2", p2.getProperty("characterEncoding"), "Cp1252");
        assertEq("p2_removed_miscase", Boolean.valueOf(p2.containsKey("characterencoding")), Boolean.FALSE);

        Properties p3 = new Properties();
        p3.setProperty("characterEncoding", "cp932");
        String u3 = (String) m.invoke(null, p3, "generic",
            "jdbc:mysql://db.local:3306/app?characterEncoding=ujis");
        assertEq("u3", u3, "jdbc:mysql://db.local:3306/app?characterEncoding=EUC_JP");
        assertEq("p3", p3.getProperty("characterEncoding"), "MS932");

        Properties p4 = new Properties();
        p4.setProperty("characterEncoding", "utf8mb4");
        String u4 = (String) m.invoke(null, p4, "postgresql",
            "jdbc:postgresql://db.local:5432/app?characterEncoding=utf8mb4");
        assertEq("u4_untouched", u4, "jdbc:postgresql://db.local:5432/app?characterEncoding=utf8mb4");
        assertEq("p4_untouched", p4.getProperty("characterEncoding"), "utf8mb4");
    }
}
`
	if err := os.WriteFile(harnessSrc, []byte(javaCode), 0o600); err != nil {
		t.Fatalf("write CharsetHarness.java: %v", err)
	}
	cp := tmpDir + string(os.PathListSeparator) + pluginsDir
	if out, err := exec.Command(javacBin, "-cp", cp, "-d", tmpDir, harnessSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile CharsetHarness.java: %v\n%s", err, string(out))
	}
	if out, err := exec.Command(javaBin, "-cp", cp, "CharsetHarness").CombinedOutput(); err != nil {
		t.Fatalf("run CharsetHarness: %v\n%s", err, string(out))
	}
}

func TestPHPPluginMySQLCharsetNormalization(t *testing.T) {
	phpBin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php not available in PATH")
	}
	pluginPath, err := filepath.Abs(filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "php", "db_manager.php"))
	if err != nil {
		t.Fatalf("resolve php plugin path: %v", err)
	}
	script := `
$src = file_get_contents($argv[1]);
if (!preg_match('/\$normalizeMysqlCharset\s*=\s*function\s*\(\$raw\)\s*\{.*?\n    \};/s', $src, $m)) {
    fwrite(STDERR, "normalizeMysqlCharset not found\n");
    exit(1);
}
eval($m[0]);
$cases = array(
    'UTF-8' => 'utf8mb4',
    'utf-8' => 'utf8mb4',
    'utf_8' => 'utf8mb4',
    'utf8mb4' => 'utf8mb4',
    '' => 'utf8mb4',
    'Cp1252' => 'latin1',
    'ISO-8859-1' => 'latin1',
    'US-ASCII' => 'ascii',
    'EUC_CN' => 'gb2312',
    'gbk' => 'gbk',
    'utf8' => 'utf8',
);
foreach ($cases as $in => $want) {
    $got = $normalizeMysqlCharset($in);
    if ($got !== $want) {
        fwrite(STDERR, "normalizeMysqlCharset($in) = $got, want $want\n");
        exit(1);
    }
}
`
	if out, err := exec.Command(phpBin, "-r", script, pluginPath).CombinedOutput(); err != nil {
		t.Fatalf("php charset check failed: %v\n%s", err, string(out))
	}
}
