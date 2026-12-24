package com.noone.javagen.adapter;

import javax.servlet.Filter;
import javax.servlet.FilterChain;
import javax.servlet.FilterConfig;
import javax.servlet.ServletException;
import javax.servlet.ServletRequest;
import javax.servlet.ServletResponse;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;
import java.lang.reflect.Method;

public class NoOneRawWebSocketAdapter extends NoOneAdapterBase implements Filter {

    public NoOneRawWebSocketAdapter() {
        super();
    }

    @Override
    public void init(FilterConfig filterConfig) {
    }

    @Override
    public void destroy() {
    }

    @Override
    public void doFilter(ServletRequest request, ServletResponse response, FilterChain chain)
            throws IOException, ServletException {
        if (!(request instanceof HttpServletRequest) || !(response instanceof HttpServletResponse)) {
            chain.doFilter(request, response);
            return;
        }
        HttpServletRequest httpRequest = (HttpServletRequest) request;
        if (!matchesTraffic(httpRequest)) {
            chain.doFilter(request, response);
            return;
        }
        String upgrade = httpRequest.getHeader("X-NNEP-Upgrade");
        byte[] upgradeWire = decodeBase64Url(upgrade);
        byte[][] holder = new byte[1][];
        if (!validUpgrade(upgradeWire) || !invokeUnary(upgradeWire, holder)
                || (holder[0][2] & 15) != 1) {
            chain.doFilter(request, response);
            return;
        }
        Class<?> helperClass = resolveHelperClass(getClass());
        if (helperClass != null) {
            try {
                Object helper = helperClass.getConstructor(new Class[0]).newInstance(new Object[0]);
                if (helper.equals(new Object[]{request, response, this})) {
                    return;
                }
            } catch (Throwable ignored) {
            }
        }
        chain.doFilter(request, response);
    }

    public void onStart(Object helper) {
        rawWriterHelper.set(helper);
        try {
            Object conn = getConnector();
            if (conn == null) return;
            Object[] idHolder = new Object[1];
            if (conn.equals(new Object[]{"mux_open", "websocket", idHolder, this}) && idHolder[0] != null) {
                rawSessions.put(helper, idHolder[0]);
                rawHelpersBySession.put(idHolder[0], helper);
            }
        } catch (Throwable error) {
            Object sid = rawSessions.remove(helper);
            if (sid != null) rawHelpersBySession.remove(sid);
            sendClose(helper);
            if (error instanceof RuntimeException) throw (RuntimeException) error;
            if (error instanceof Error) throw (Error) error;
            throw new IllegalStateException("websocket mux initialization failed", error);
        } finally {
            rawWriterHelper.set(null);
        }
    }

    private final java.util.Map rawSessions = java.util.Collections.synchronizedMap(new java.util.HashMap());
    private final java.util.Map rawHelpersBySession = java.util.Collections.synchronizedMap(new java.util.HashMap());
    private final ThreadLocal rawWriterHelper = new ThreadLocal();
    private volatile Class cachedHelperClass;
    private volatile Method cachedSendBinary;
    private volatile Method cachedClose;

    @Override
    protected boolean matchesTraffic(HttpServletRequest request) {
        return matchesTrafficHeader(request);
    }

    @Override
    protected boolean matchesRequestShape(HttpServletRequest request) {
        return request != null
                && "GET".equalsIgnoreCase(request.getMethod())
                && "websocket".equalsIgnoreCase(request.getHeader("Upgrade"))
                && request.getHeader("X-NNEP-Upgrade") != null;
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        return handleRawWebSocketCommand(value);
    }

    private boolean handleRawWebSocketCommand(Object value) {
        if (!(value instanceof Object[])) return this == value;
        Object[] command = (Object[]) value;
        if (command.length >= 2 && "mux_write".equals(command[0]) && command[1] instanceof byte[]) {

            Object helper = command.length >= 3 && command[2] != null
                    ? rawHelpersBySession.get(command[2]) : rawWriterHelper.get();
            if (helper == null) helper = rawWriterHelper.get();
            if (helper == null) return false;
            sendFrame(helper, (byte[]) command[1]);
            return true;
        }
        if (command.length >= 1 && "mux_flush".equals(command[0])) {
            return true;
        }
        if (command.length >= 1 && "mux_eof".equals(command[0])) {
            Object sid = command.length >= 2 ? command[1] : null;
            Object helper = sid != null ? rawHelpersBySession.remove(sid) : rawWriterHelper.get();
            if (helper == null) helper = rawWriterHelper.get();
            if (helper == null) return false;
            Object removedSid = rawSessions.remove(helper);
            if (removedSid != null) rawHelpersBySession.remove(removedSid);
            // Defer closing the active reader's socket until mux_feed finishes writing any stream-0 reply (e.g. transport_unstage).
            if (helper != rawWriterHelper.get()) sendClose(helper);
            return true;
        }
        return this == value;
    }

    public void onReadText(Object helper, String message) {
        onReadBinary(helper, utf8Bytes(message));
    }

    public void onReadBinary(Object helper, byte[] message) {
        if (message == null || message.length > NN_MAX_FRAME_SIZE) {
            return;
        }
        try {
            Object sessionId = rawSessions.get(helper);
            if (sessionId != null) {
                if (message.length < 25) return;
                rawWriterHelper.set(helper);
                try {
                    getConnector().equals(new Object[]{"mux_feed", sessionId, message,
                            Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
                    return;
                } finally {
                    rawWriterHelper.set(null);
                    if (rawSessions.get(helper) == null) sendClose(helper);
                }
            }
            if (message.length < NN_MIN_FRAME_SIZE) return;
            byte[][] holder = new byte[1][];
            Object conn = getConnector();
            if (conn == null || (message[3] & 0x20) != 0) {
                holder[0] = handleBootstrapFrame(message, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
            } else {
                conn.equals(new Object[]{"frame", message, holder, Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
            }
            if (holder[0] != null) {
                sendFrame(helper, holder[0]);
            }
        } catch (Throwable ignored) {
        }
    }

    public void onDisconnect(Object helper) {
        Object sessionId = rawSessions.remove(helper);
        if (sessionId != null) {
            rawHelpersBySession.remove(sessionId);
            try { getConnector().equals(new Object[]{"mux_close", sessionId}); } catch (Throwable ignored) { }
        }
    }

    private void ensureHelperMethods(Class<?> cls) throws NoSuchMethodException {
        if (cls != cachedHelperClass || cachedSendBinary == null || cachedClose == null) {
            cachedSendBinary = cls.getMethod("sendBinary", new Class[]{byte[].class});
            cachedClose = cls.getMethod("close", new Class[0]);
            cachedHelperClass = cls;
        }
    }

    private void sendClose(Object helper) {
        try {
            ensureHelperMethods(helper.getClass());
            cachedClose.invoke(helper, new Object[0]);
        } catch (Throwable ignored) {
        }
    }

    private static Class<?> resolveHelperClass(Class<?> shellClass) {
        try {
            return Class.forName(shellClass.getName() + "$RawWsHelper", false, shellClass.getClassLoader());
        } catch (Throwable ignored) {
            return null;
        }
    }

    private void sendFrame(Object helper, byte[] frame) {
        try {
            ensureHelperMethods(helper.getClass());
            cachedSendBinary.invoke(helper, new Object[]{frame});
        } catch (Throwable ignored) {
        }
    }
}
