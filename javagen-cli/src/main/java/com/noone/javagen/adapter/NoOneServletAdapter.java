package com.noone.javagen.adapter;

import javax.servlet.Servlet;
import javax.servlet.ServletConfig;
import javax.servlet.ServletException;
import javax.servlet.ServletRequest;
import javax.servlet.ServletResponse;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;

public class NoOneServletAdapter extends NoOneAdapterBase implements Servlet {

    @Override
    protected boolean standaloneEntry() { return true; }

    private transient ServletConfig config;

    public NoOneServletAdapter() {
        super();
    }

    @Override
    public void init(ServletConfig config) throws ServletException {
        this.config = config;
    }

    @Override
    public ServletConfig getServletConfig() {
        return this.config;
    }

    @Override
    public String getServletInfo() {
        return "";
    }

    @Override
    public void destroy() {
        connector = null;
    }

    @Override
    public void service(ServletRequest req, ServletResponse resp) throws ServletException, IOException {
        if (!(req instanceof HttpServletRequest) || !(resp instanceof HttpServletResponse)) {
            return;
        }
        HttpServletRequest httpReq = (HttpServletRequest) req;
        HttpServletResponse httpResp = (HttpServletResponse) resp;
        if (!matchesTraffic(httpReq)) {
            writeFallbackResponse(httpResp);
            return;
        }
        handleNnep(httpReq, httpResp);
    }
}
