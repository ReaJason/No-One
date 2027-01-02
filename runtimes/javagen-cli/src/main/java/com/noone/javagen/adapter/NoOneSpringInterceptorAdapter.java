package com.noone.javagen.adapter;

import org.springframework.web.servlet.HandlerInterceptor;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;

public class NoOneSpringInterceptorAdapter extends NoOneAdapterBase implements HandlerInterceptor {

    public NoOneSpringInterceptorAdapter() {
        super();
    }

    @Override
    public boolean preHandle(HttpServletRequest req, HttpServletResponse resp, Object handler) throws Exception {
        if (!matchesTraffic(req)) {
            return true;
        }
        handleNnep(req, resp);
        return false;
    }
}
