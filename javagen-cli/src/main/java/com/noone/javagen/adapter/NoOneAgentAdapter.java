package com.noone.javagen.adapter;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.lang.reflect.Method;

public class NoOneAgentAdapter extends NoOneAdapterBase {

    public NoOneAgentAdapter() {
        super();
    }

    @Override
    public boolean equals(Object obj) {
        if (this == obj) {
            return true;
        }
        if (bridgeCommand(obj)) {
            return true;
        }
        if (!(obj instanceof Object[])) {
            return false;
        }
        Object[] args = (Object[]) obj;
        HttpServletRequest request = findRequest(args);
        HttpServletResponse response = findResponse(args);
        if (request == null || response == null) {
            return false;
        }
        if (!matchesTraffic(request)) {
            return false;
        }
        try {
            handleNnep(request, response);
        } catch (Throwable ignored) {
            return false;
        }
        markHandled(args);
        return true;
    }

    private static HttpServletRequest findRequest(Object[] args) {
        for (int i = 0; i < args.length; i++) {
            if (args[i] instanceof HttpServletRequest) {
                return (HttpServletRequest) args[i];
            }
        }
        for (int i = 0; i < args.length; i++) {
            Object candidate = invokeNoArg(args[i], "getServletRequest");
            if (candidate instanceof HttpServletRequest) {
                return (HttpServletRequest) candidate;
            }
            candidate = invokeNoArg(args[i], "getHttpServletRequest");
            if (candidate instanceof HttpServletRequest) {
                return (HttpServletRequest) candidate;
            }
            candidate = invokeNoArg(args[i], "getRequest");
            if (candidate instanceof HttpServletRequest) {
                return (HttpServletRequest) candidate;
            }
        }
        return null;
    }

    private static HttpServletResponse findResponse(Object[] args) {
        for (int i = 0; i < args.length; i++) {
            if (args[i] instanceof HttpServletResponse) {
                return (HttpServletResponse) args[i];
            }
        }
        for (int i = 0; i < args.length; i++) {
            Object candidate = invokeNoArg(args[i], "getServletResponse");
            if (candidate instanceof HttpServletResponse) {
                return (HttpServletResponse) candidate;
            }
            candidate = invokeNoArg(args[i], "getHttpServletResponse");
            if (candidate instanceof HttpServletResponse) {
                return (HttpServletResponse) candidate;
            }
        }
        for (int i = 0; i < args.length; i++) {
            Object candidate = invokeNoArg(args[i], "getResponse");
            if (candidate instanceof HttpServletResponse) {
                return (HttpServletResponse) candidate;
            }
        }
        return null;
    }

    private static Object invokeNoArg(Object target, String name) {
        if (target == null) {
            return null;
        }
        try {
            Method method = target.getClass().getMethod(name);
            return method.invoke(target);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void markHandled(Object[] args) {
        for (int i = 0; i < args.length; i++) {
            Object arg = args[i];
            if (arg == null) {
                continue;
            }
            try {
                Method method = arg.getClass().getMethod("setHandled", new Class[]{boolean.class});
                method.invoke(arg, new Object[]{Boolean.TRUE});
            } catch (Throwable ignored) {
            }
        }
    }
}
