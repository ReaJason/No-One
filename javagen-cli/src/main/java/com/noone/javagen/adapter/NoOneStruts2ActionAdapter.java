package com.noone.javagen.adapter;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;
import java.lang.reflect.Method;

public class NoOneStruts2ActionAdapter extends NoOneAdapterBase {

    public NoOneStruts2ActionAdapter() {
        super();
    }

    public void execute() throws Exception {
        ClassLoader loader = Thread.currentThread().getContextClassLoader();
        Class<?> actionContext = Class.forName("com.opensymphony.xwork2.ActionContext", true, loader);
        Object context = actionContext.getMethod("getContext", new Class[0]).invoke(null, new Object[0]);
        Method get = actionContext.getMethod("get", new Class[]{String.class});
        HttpServletRequest request = (HttpServletRequest) get.invoke(context,
                new Object[]{"com.opensymphony.xwork2.dispatcher.HttpServletRequest"});
        HttpServletResponse response = (HttpServletResponse) get.invoke(context,
                new Object[]{"com.opensymphony.xwork2.dispatcher.HttpServletResponse"});
        if (!matchesTraffic(request)) {
            return;
        }
        try {
            handleNnep(request, response);
        } catch (IOException ignored) {
        }
    }
}
