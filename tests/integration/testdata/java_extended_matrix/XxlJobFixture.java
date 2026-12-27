import com.xxl.job.core.biz.model.ReturnT;
import com.xxl.job.core.executor.XxlJobExecutor;
import com.xxl.job.core.handler.IJobHandler;

import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Map;

public final class XxlJobFixture {
    private static final String GATE_HEADER = "X-NoOne-Gate";

    public static final class BaselineHandler extends IJobHandler {
        public ReturnT<String> execute(String param) {
            return new ReturnT<String>(200, "business_ok");
        }

        public void execute() throws Exception {
        }
    }

    public static void main(String[] args) throws Exception {
        XxlJobExecutor.registJobHandler("fixture_business", new BaselineHandler());
        startEmbedServer();
        MatrixHttp.start(new MatrixHttp.Handler() {
            @Override
            public byte[] handle(String path, Map<String, String> headers, byte[] body) throws Exception {
                if ("/business".equals(path)) {
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/verify".equals(path)) {
                    String param = GATE_HEADER + "=not-matched|"
                            + Base64.getEncoder().encodeToString("verify".getBytes(StandardCharsets.UTF_8));
                    String result = invokeInjected(param);
                    if (result != null && result.length() > 0) {
                        throw new IllegalStateException("XXL-JOB shell matched an unmatched request");
                    }
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/wire".equals(path)) {
                    String gate = header(headers, GATE_HEADER);
                    String param = GATE_HEADER + "=" + gate + "|"
                            + Base64.getEncoder().encodeToString(body);
                    String result = invokeInjected(param);
                    if (result == null || result.length() == 0) {
                        throw new IllegalStateException("XXL-JOB shell did not handle matched invocation: gate="
                                + gate + " param=" + param + " result=" + result);
                    }
                    return Base64.getDecoder().decode(result);
                }
                return null;
            }
        });
    }

    private static void startEmbedServer() {
        try {
            Class<?> serverType = Class.forName("com.xxl.job.core.server.EmbedServer");
            Object server = serverType.getDeclaredConstructor().newInstance();
            serverType.getMethod("start", String.class, int.class, String.class, String.class)
                    .invoke(server, "0.0.0.0", Integer.valueOf(8080),
                            "noone-extended-matrix", "matrix-token");
            for (int attempt = 0; attempt < 100; attempt++) {
                try {
                    new Socket("127.0.0.1", 8080).close();
                    return;
                } catch (Exception ignored) {
                    Thread.sleep(100L);
                }
            }
            throw new IllegalStateException("XXL-JOB embedded server did not listen on 8080");
        } catch (ClassNotFoundException missing) {
        } catch (Exception error) {
            throw new IllegalStateException("start XXL-JOB embedded server", error);
        }
    }

    private static String invokeInjected(String param) throws Exception {
        Field repositoryField = field(XxlJobExecutor.class, "jobHandlerRepository");
        repositoryField.setAccessible(true);
        Object repository = repositoryField.get(null);
        if (!(repository instanceof Map)) {
            throw new IllegalStateException("XXL-JOB jobHandlerRepository unavailable");
        }
        Object injected = null;
        for (Object handler : ((Map<?, ?>) repository).values()) {
            if (handler == null) {
                continue;
            }
            Object target = fieldValue(handler, "target");
            if (target != null && target.getClass() != BaselineHandler.class) {
                injected = handler;
                break;
            }
        }
        if (injected == null) {
            throw new IllegalStateException("No XXL-JOB shell handler registered");
        }
        try {
            Method legacy = injected.getClass().getMethod("execute", String.class);
            Object result = legacy.invoke(injected, param);
            if (result instanceof ReturnT) {
                return (String) ((ReturnT<?>) result).getContent();
            }
            return result == null ? null : String.valueOf(result);
        } catch (NoSuchMethodException legacyMissing) {
        }
        Class<?> contextType = Class.forName("com.xxl.job.core.context.XxlJobContext");
        Object context = contextType.getConstructor(long.class, String.class, String.class, int.class, int.class)
                .newInstance(Long.valueOf(1L), param, "", Integer.valueOf(0), Integer.valueOf(1));
        contextType.getMethod("setXxlJobContext", contextType).invoke(null, context);
        try {
            injected.getClass().getMethod("execute").invoke(injected);
            Object result = contextType.getMethod("getHandleMsg").invoke(context);
            return result == null ? null : String.valueOf(result);
        } finally {
            contextType.getMethod("setXxlJobContext", contextType).invoke(null, new Object[]{null});
        }
    }

    private static Object fieldValue(Object target, String name) throws Exception {
        Field value = field(target.getClass(), name);
        if (value == null) {
            return null;
        }
        value.setAccessible(true);
        return value.get(target);
    }

    private static Field field(Class<?> type, String name) {
        for (Class<?> current = type; current != null; current = current.getSuperclass()) {
            try {
                return current.getDeclaredField(name);
            } catch (NoSuchFieldException ignored) {
            }
        }
        return null;
    }

    private static String header(Map<String, String> headers, String name) {
        for (Map.Entry<String, String> entry : headers.entrySet()) {
            if (name.equalsIgnoreCase(entry.getKey())) {
                return entry.getValue();
            }
        }
        return "";
    }
}
