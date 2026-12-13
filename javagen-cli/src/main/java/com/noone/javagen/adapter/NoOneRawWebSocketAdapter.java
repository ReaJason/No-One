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
    }

    public void onReadText(Object helper, String message) {
        onReadBinary(helper, message.getBytes(java.nio.charset.Charset.forName("UTF-8")));
    }

    public void onReadBinary(Object helper, byte[] message) {
        byte[] body = decodeConfiguredPayloadRaw(message);
        if (body == null || body.length < NN_MIN_FRAME_SIZE || body.length > NN_MAX_FRAME_SIZE) {
            return;
        }
        try {
            byte[][] holder = new byte[1][];
            Object conn = getConnector();
            if (conn.equals(new Object[]{body, holder, Integer.valueOf((int) (System.currentTimeMillis() / 1000L))})
                    && holder[0] != null) {
                sendFrame(helper, encodeConfiguredPayloadRaw(holder[0], null));
            }
        } catch (Throwable ignored) {
        }
    }

    public void onDisconnect(Object helper) {
    }

    private static Class<?> resolveHelperClass(Class<?> shellClass) {
        try {
            return Class.forName(shellClass.getName() + "$RawWsHelper", false, shellClass.getClassLoader());
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void sendFrame(Object helper, byte[] frame) {
        try {
            Method method = helper.getClass().getMethod("sendBinary", new Class[]{byte[].class});
            method.invoke(helper, new Object[]{frame});
        } catch (Throwable ignored) {
        }
    }
}
