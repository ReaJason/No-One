import java.util.Hashtable;

/** Test fixture plugin v1.0 (same binary class name as v2 to verify hot-reload without LinkageError). */
public final class KvEchoPlugin {
    private int invocations = 0;

    public boolean equals(Object obj) {
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) { invocations = 0; return true; }
        if (!"exec".equals(action) || ctx.length < 3) return false;
        Hashtable args = (Hashtable) ctx[1];
        Hashtable out = (Hashtable) ctx[2];
        invocations++;
        out.put("ver", "1.0".getBytes());
        out.put("invocations", Integer.toString(invocations).getBytes());
        byte[] msg = (byte[]) args.get("msg");
        if (msg != null) out.put("echo_msg", msg);
        return true;
    }
}
