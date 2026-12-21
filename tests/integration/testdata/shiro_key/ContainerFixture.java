package fixture.container;

import fixture.support.PluginRuntime;
import org.apache.catalina.Context;
import org.apache.catalina.Wrapper;
import org.apache.catalina.startup.Tomcat;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.Arrays;

public final class ContainerFixture {

    private ContainerFixture() {
    }

    public static void main(String[] args) {
        int exitCode = 0;
        try {
            if (args.length < 3) {
                throw new IllegalArgumentException(
                    "usage: ContainerFixture <plugin-class> <webapp-docbase> <work-dir>");
            }
            run(args[0], Paths.get(args[1]).toAbsolutePath(), Paths.get(args[2]).toAbsolutePath());
            System.out.println("SHIRO_KEY_FIXTURE_OK container");
        } catch (Throwable failure) {
            System.err.println(PluginRuntime.describe(failure));
            exitCode = 1;
        }
        System.exit(exitCode);
    }

    private static void run(String pluginPath, Path docBase, Path workDir) throws Exception {
        PluginRuntime.assertClassMissing("org.apache.shiro.SecurityUtils");
        PluginRuntime.assertClassMissing("org.springframework.web.context.WebApplicationContext");
        Path base = workDir.resolve("tomcat");
        Files.createDirectories(base);
        Tomcat tomcat = new Tomcat();
        tomcat.setBaseDir(base.toString());
        tomcat.setPort(0);
        tomcat.getConnector();
        Context context = tomcat.addWebapp("", docBase.toString());
        context.addApplicationListener("fixture.webapp.WebappShiroBinding");
        Wrapper wrapper = Tomcat.addServlet(context, "shiroKey", "fixture.webapp.WebappKeyServlet");
        wrapper.setLoadOnStartup(1);
        context.addServletMappingDecoded("/key", "shiroKey");
        tomcat.start();
        final String endpoint = "http://127.0.0.1:" + tomcat.getConnector().getLocalPort() + "/key";
        try {
            String initialBody = PluginRuntime.waitForHttp(endpoint, 30000L);
            KeySnapshot initial = KeySnapshot.parse(initialBody);
            initial.assertCurrent(PluginRuntime.pattern(0x10, 16));
            Object plugin = PluginRuntime.loadPlugin(pluginPath);
            PluginRuntime.runKeyScenario(plugin, new HttpKeyReader(endpoint));
        } finally {
            tomcat.stop();
            tomcat.destroy();
        }
    }

    private static final class HttpKeyReader implements PluginRuntime.KeyReader {
        private final String endpoint;

        HttpKeyReader(String endpoint) {
            this.endpoint = endpoint;
        }

        public byte[] encryption() throws Exception {
            return KeySnapshot.parse(PluginRuntime.httpGet(endpoint, 5000)).encryption;
        }

        public byte[] decryption() throws Exception {
            return KeySnapshot.parse(PluginRuntime.httpGet(endpoint, 5000)).decryption;
        }
    }

    private static final class KeySnapshot {
        private final String managerClass;
        private final String securityManagerClass;
        private final String classLoaderClass;
        private final byte[] encryption;
        private final byte[] decryption;

        private KeySnapshot(String managerClass, String securityManagerClass,
                            String classLoaderClass, byte[] encryption, byte[] decryption) {
            this.managerClass = managerClass;
            this.securityManagerClass = securityManagerClass;
            this.classLoaderClass = classLoaderClass;
            this.encryption = encryption;
            this.decryption = decryption;
        }

        static KeySnapshot parse(String body) {
            String[] lines = body.replace("\r", "").split("\n");
            PluginRuntime.require(lines.length >= 5, "unexpected webapp key response: " + body);
            return new KeySnapshot(
                lines[0].trim(), lines[1].trim(), lines[2].trim(),
                decodeHex(lines[3].trim()), decodeHex(lines[4].trim()));
        }

        void assertCurrent(byte[] expected) {
            PluginRuntime.require(managerClass.indexOf("CookieRememberMeManager") >= 0,
                "webapp manager class mismatch: " + managerClass);
            PluginRuntime.require(securityManagerClass.indexOf("DefaultWebSecurityManager") >= 0,
                "webapp security manager class mismatch: " + securityManagerClass);
            PluginRuntime.require(classLoaderClass.indexOf("WebappClassLoader") >= 0,
                "webapp Shiro classes were not loaded by WebappClassLoader: " + classLoaderClass);
            PluginRuntime.require(Arrays.equals(expected, encryption),
                "webapp encryption key readback mismatch");
            PluginRuntime.require(Arrays.equals(expected, decryption),
                "webapp decryption key readback mismatch");
        }

        private static byte[] decodeHex(String value) {
            PluginRuntime.require((value.length() % 2) == 0, "invalid hex value: " + value);
            byte[] result = new byte[value.length() / 2];
            for (int i = 0; i < result.length; i++) {
                int high = Character.digit(value.charAt(i * 2), 16);
                int low = Character.digit(value.charAt(i * 2 + 1), 16);
                PluginRuntime.require(high >= 0 && low >= 0, "invalid hex value: " + value);
                result[i] = (byte) ((high << 4) | low);
            }
            return result;
        }
    }
}
