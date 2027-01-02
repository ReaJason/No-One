package com.noone.javagen.adapter;

import javax.servlet.ServletContextEvent;
import javax.servlet.ServletContextListener;
import javax.servlet.ServletRequest;
import javax.servlet.ServletRequestEvent;
import javax.servlet.ServletRequestListener;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;

public class NoOneListenerAdapter extends NoOneAdapterBase
        implements ServletContextListener, ServletRequestListener {

    public NoOneListenerAdapter() {
        super();
    }

    private Object getResponseFromRequest(Object request) throws Exception {
        Object current = request;
        for (int depth = 0; current != null && depth < 4; depth++) {
            if (current instanceof HttpServletResponse) return current;
            try {
                java.lang.reflect.Method method = current.getClass().getMethod("getResponse", new Class[0]);
                Object response = method.invoke(current, new Object[0]);
                if (response != null) return response;
            } catch (NoSuchMethodException ignored) {
            }
            if (current instanceof ServletRequest) {
                ServletRequest original = (ServletRequest) current;
                Object response = original.getAttribute("javax.servlet.http.HttpServletResponse");
                if (response != null) return response;
            }
            Object next = null;
            for (Class<?> type = current.getClass(); type != null && next == null; type = type.getSuperclass()) {
                java.lang.reflect.Field[] fields = type.getDeclaredFields();
                for (int index = 0; index < fields.length; index++) {
                    java.lang.reflect.Field field = fields[index];
                    if (!"response".equals(field.getName()) && !"request".equals(field.getName())
                            && !"facade".equals(field.getName()) && !"res".equals(field.getName())) continue;
                    field.setAccessible(true);
                    Object value = field.get(current);
                    if (value != null && value != current) {
                        next = value;
                        break;
                    }
                }
            }
            current = next;
        }
        return null;
    }

    @Override
    public void contextInitialized(ServletContextEvent sce) {
    }

    @Override
    public void contextDestroyed(ServletContextEvent sce) {
        shutdownAdapter();
    }

    @Override
    public void requestInitialized(ServletRequestEvent sre) {
        ServletRequest request = sre.getServletRequest();
        if (!(request instanceof HttpServletRequest)) return;
        HttpServletRequest httpReq = (HttpServletRequest) request;
        if (!matchesTraffic(httpReq)) return;
        try {
            Object response = getResponseFromRequest(request);
            if (response instanceof HttpServletResponse) {
                HttpServletResponse httpResp = (HttpServletResponse) response;
                handleNnep(httpReq, httpResp);
                httpResp.flushBuffer();
            }
        } catch (Exception e) {
            try {
                Object response = getResponseFromRequest(request);
                if (response instanceof HttpServletResponse) {
                    HttpServletResponse httpResp = (HttpServletResponse) response;
                    writeNnepResponse(httpResp, HttpServletResponse.SC_INTERNAL_SERVER_ERROR, null);
                    httpResp.flushBuffer();
                }
            } catch (Exception ignored) {
            }
        }
    }

    @Override
    public void requestDestroyed(ServletRequestEvent sre) {
    }
}
