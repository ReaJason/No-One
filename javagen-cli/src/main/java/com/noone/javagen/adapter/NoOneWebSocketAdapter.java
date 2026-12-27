package com.noone.javagen.adapter;

import javax.websocket.CloseReason;
import javax.websocket.EndpointConfig;
import javax.websocket.MessageHandler;
import javax.websocket.Session;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.ByteBuffer;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

public class NoOneWebSocketAdapter extends NoOneAdapterBase implements MessageHandler.Whole<byte[]> {

    private final Map wsSessions = Collections.synchronizedMap(new HashMap());
    private final Map wsByMuxId = Collections.synchronizedMap(new HashMap());
    private final ThreadLocal activeWsSession = new ThreadLocal();
    private volatile Session boundSession;

    public NoOneWebSocketAdapter() {
        super();
    }

    @Override
    protected Class defineBootstrapClass(String className, byte[] bytes) {
        try {
            enableReflectiveModuleAccess();
            ClassLoader loader = new URLClassLoader(new URL[0], resolveParentLoader());
            Method defineClass = ClassLoader.class.getDeclaredMethod(
                    "defineClass", new Class[]{String.class, byte[].class, Integer.TYPE, Integer.TYPE});
            defineClass.setAccessible(true);
            return (Class) defineClass.invoke(
                    loader, new Object[]{className, bytes, Integer.valueOf(0), Integer.valueOf(bytes.length)});
        } catch (Throwable error) {
            throw new IllegalStateException(error);
        }
    }

    private static void enableReflectiveModuleAccess() {
        try {
            Class unsafeCls = Class.forName("sun.misc.Unsafe");
            Field theUnsafe = unsafeCls.getDeclaredField("theUnsafe");
            theUnsafe.setAccessible(true);
            Object unsafe = theUnsafe.get(null);
            Object baseModule = Class.class.getMethod("getModule", new Class[0]).invoke(Object.class, new Object[0]);
            Field modField = Class.class.getDeclaredField("module");
            long offset = ((Long) unsafeCls.getMethod("objectFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{modField})).longValue();
            unsafeCls.getMethod("getAndSetObject", new Class[]{Object.class, Long.TYPE, Object.class})
                    .invoke(unsafe, NoOneWebSocketAdapter.class, Long.valueOf(offset), baseModule);
        } catch (Throwable ignored) {
        }
    }

    public void onOpen(Session session, EndpointConfig config) {
        if (session == null) return;
        if (!matchesWsQuery(session)) {
            closeSessionQuietly(session);
            return;
        }
        this.boundSession = session;
        try {
            session.setMaxBinaryMessageBufferSize(52428800);
        } catch (Throwable ignored) {
        }
        try {
            Method typedAdd = session.getClass().getMethod("addMessageHandler",
                    new Class[]{Class.class, MessageHandler.Whole.class});
            typedAdd.invoke(session, new Object[]{byte[].class, this});
            return;
        } catch (Throwable ignored) {
        }
        session.addMessageHandler(this);
    }

    private boolean matchesWsQuery(Session session) {
        String[] rules = cfgReqMatchRules();
        if (rules != null && rules.length >= 4) {
            for (int i = 0; i + 3 < rules.length; i += 4) {
                if (!matchWsRule(session, rules[i], rules[i + 1], rules[i + 2], rules[i + 3])) {
                    return false;
                }
            }
            return true;
        }
        String mode = cfgTrafficMode();
        if (!"req_param".equals(mode)) {
            return true;
        }
        String name = cfgTrafficName;
        String value = cfgTrafficValue;
        if (name == null || name.length() == 0) return true;
        try {
            Map params = session.getRequestParameterMap();
            if (params != null) {
                Object vals = params.get(name);
                if (vals instanceof List) {
                    List list = (List) vals;
                    for (int i = 0; i < list.size(); i++) {
                        String v = String.valueOf(list.get(i));
                        if (value == null || value.length() == 0 || value.equals(v)) return true;
                    }
                }
            }
        } catch (Throwable ignored) {
        }
        return false;
    }

    private static boolean matchWsRule(Session session, String loc, String name, String op, String expected) {
        String l = loc == null ? "" : loc.toLowerCase();
        String normOp = op == null ? "exact" : op.toLowerCase();
        String exp = expected == null ? "" : expected;
        try {
            if ("query".equals(l)) {
                Map params = session.getRequestParameterMap();
                if (params == null || name == null) return false;
                Object vals = params.get(name);
                if (vals instanceof List) {
                    List list = (List) vals;
                    for (int i = 0; i < list.size(); i++) {
                        if (matchValue(String.valueOf(list.get(i)), normOp, exp)) return true;
                    }
                }
                return false;
            }
            if ("path".equals(l)) {
                String path = session.getRequestURI() != null ? session.getRequestURI().getPath() : null;
                return matchValue(path, normOp, exp);
            }
            if ("header".equals(l) || "cookie".equals(l)) {
                Map props = session.getUserProperties();
                if (props != null && name != null) {
                    Object v = lookupMapIgnoreCase(props, name);
                    if (v != null) return matchValue(String.valueOf(v), normOp, exp);
                }
                return false;
            }
        } catch (Throwable ignored) {
        }
        return false;
    }

    @Override
    public void onMessage(byte[] message) {
        Session session = this.boundSession;
        if (session == null || message == null || message.length > NN_MAX_FRAME_SIZE) {
            return;
        }
        activeWsSession.set(session);
        try {
            Object muxSid = wsSessions.get(session);
            if (muxSid != null) {
                if (message.length < 25) return;
                Object conn = getConnector();
                if (conn != null) {
                    conn.equals(new Object[]{"mux_feed", muxSid, message,
                            Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
                }
                return;
            }
            if (message.length < NN_MIN_FRAME_SIZE) return;
            Object conn = getConnector();
            byte[][] holder = new byte[1][];
            if (conn == null || (message[3] & 0x20) != 0) {
                holder[0] = handleBootstrapFrame(message, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
            } else if (validUpgrade(message) && invokeUnary(message, holder) && holder[0] != null
                    && holder[0].length >= 4 && (holder[0][2] & 15) == 1) {
                sendBinaryFrame(session, holder[0]);
                Object[] idHolder = new Object[1];
                if (conn.equals(new Object[]{"mux_open", "websocket", idHolder, this}) && idHolder[0] != null) {
                    wsSessions.put(session, idHolder[0]);
                    wsByMuxId.put(idHolder[0], session);
                }
                return;
            } else {
                conn.equals(new Object[]{"frame", message, holder,
                        Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
            }
            if (holder[0] != null) {
                sendBinaryFrame(session, holder[0]);
            }
        } catch (Throwable ignored) {
        } finally {
            activeWsSession.set(null);
            if (wsSessions.get(session) == null && !session.isOpen()) {
                wsByMuxId.values().remove(session);
            }
        }
    }

    public void onClose(Session session, CloseReason closeReason) {
        cleanupSession(session);
    }

    public void onError(Session session, Throwable thr) {
        cleanupSession(session);
    }

    private void cleanupSession(Session session) {
        if (session == null) return;
        Object muxSid = wsSessions.remove(session);
        if (muxSid != null) {
            wsByMuxId.remove(muxSid);
            try {
                Object conn = getConnector();
                if (conn != null) conn.equals(new Object[]{"mux_close", muxSid});
            } catch (Throwable ignored) {
            }
        }
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        if (!(value instanceof Object[])) return this == value;
        Object[] command = (Object[]) value;
        if (command.length >= 2 && "mux_write".equals(command[0]) && command[1] instanceof byte[]) {
            Session target = command.length >= 3 && command[2] != null
                    ? (Session) wsByMuxId.get(command[2])
                    : (Session) activeWsSession.get();
            if (target == null) target = (Session) activeWsSession.get();
            if (target == null) target = this.boundSession;
            if (target == null) return false;
            sendBinaryFrame(target, (byte[]) command[1]);
            return true;
        }
        if (command.length >= 1 && "mux_flush".equals(command[0])) {
            return true;
        }
        if (command.length >= 1 && "mux_eof".equals(command[0])) {
            Object sid = command.length >= 2 ? command[1] : null;
            Session target = sid != null ? (Session) wsByMuxId.remove(sid) : (Session) activeWsSession.get();
            if (target == null) target = (Session) activeWsSession.get();
            if (target == null) return false;
            Object removedSid = wsSessions.remove(target);
            if (removedSid != null) wsByMuxId.remove(removedSid);
            if (target != activeWsSession.get()) closeSessionQuietly(target);
            return true;
        }
        return this == value;
    }

    private static void sendBinaryFrame(Session session, byte[] frame) {
        if (session == null || frame == null || !session.isOpen()) return;
        try {
            synchronized (session) {
                session.getBasicRemote().sendBinary(ByteBuffer.wrap(frame));
            }
        } catch (Throwable ignored) {
        }
    }

    private static void closeSessionQuietly(Session session) {
        if (session == null) return;
        try {
            if (session.isOpen()) session.close();
        } catch (Throwable ignored) {
        }
    }
}
