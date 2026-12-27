package com.noone.javagen.adapter;

import org.eclipse.jetty.server.Request;

import javax.servlet.ServletException;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;

public class NoOneJettyHandlerAdapter extends NoOneAdapterBase {

    public volatile Object nextHandler;

    public NoOneJettyHandlerAdapter() {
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
                    .invoke(unsafe, NoOneJettyHandlerAdapter.class, Long.valueOf(offset), baseModule);
        } catch (Throwable ignored) {
        }
    }

    public void handle(String target, Request baseRequest, HttpServletRequest request, HttpServletResponse response)
            throws IOException, ServletException {
        if (matchesTraffic(request)) {
            try {
                handleNnep(request, response);
            } finally {
                if (baseRequest != null) {
                    try {
                        baseRequest.setHandled(true);
                    } catch (Throwable ignored) {
                    }
                }
            }
            return;
        }
        Object next = this.nextHandler;
        if (next != null) {
            try {
                Method m = next.getClass().getMethod("handle",
                        new Class[]{String.class, Request.class, HttpServletRequest.class, HttpServletResponse.class});
                m.setAccessible(true);
                m.invoke(next, new Object[]{target, baseRequest, request, response});
            } catch (java.lang.reflect.InvocationTargetException e) {
                Throwable cause = e.getTargetException();
                if (cause instanceof IOException) throw (IOException) cause;
                if (cause instanceof ServletException) throw (ServletException) cause;
                if (cause instanceof RuntimeException) throw (RuntimeException) cause;
                throw new ServletException(cause);
            } catch (RuntimeException e) {
                throw e;
            } catch (Throwable t) {
                throw new ServletException(t);
            }
        }
    }

    public void handle(String target, HttpServletRequest request, HttpServletResponse response, int dispatch)
            throws IOException, ServletException {
        if (matchesTraffic(request)) {
            try {
                handleNnep(request, response);
            } finally {
                if (request instanceof Request) {
                    try {
                        ((Request) request).setHandled(true);
                    } catch (Throwable ignored) {
                    }
                }
            }
            return;
        }
        Object next = this.nextHandler;
        if (next != null) {
            try {
                Method m = next.getClass().getMethod("handle",
                        new Class[]{String.class, HttpServletRequest.class, HttpServletResponse.class, Integer.TYPE});
                m.setAccessible(true);
                m.invoke(next, new Object[]{target, request, response, Integer.valueOf(dispatch)});
            } catch (java.lang.reflect.InvocationTargetException e) {
                Throwable cause = e.getTargetException();
                if (cause instanceof IOException) throw (IOException) cause;
                if (cause instanceof ServletException) throw (ServletException) cause;
                if (cause instanceof RuntimeException) throw (RuntimeException) cause;
                throw new ServletException(cause);
            } catch (RuntimeException e) {
                throw e;
            } catch (Throwable t) {
                throw new ServletException(t);
            }
        }
    }
}
