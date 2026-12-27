package com.noone.javagen.adapter;

import org.apache.catalina.Valve;
import org.apache.catalina.connector.Request;
import org.apache.catalina.connector.Response;

import javax.servlet.ServletException;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;

public class NoOneValveAdapter extends NoOneAdapterBase implements Valve {

    private Valve next;

    public NoOneValveAdapter() {
        super();
    }

    @Override
    public Valve getNext() {
        return this.next;
    }

    @Override
    public void setNext(Valve valve) {
        this.next = valve;
    }

    @Override
    public void backgroundProcess() {
    }

    @Override
    public boolean isAsyncSupported() {
        return this.next != null && this.next.isAsyncSupported();
    }

    @Override
    public void invoke(Request request, Response response) throws IOException, ServletException {
        HttpServletRequest httpReq = request.getRequest();
        HttpServletResponse httpResp = response.getResponse();
        if (!matchesTraffic(httpReq)) {
            if (this.next != null) {
                this.next.invoke(request, response);
            }
            return;
        }
        handleNnep(httpReq, httpResp);
    }

    @Override
    public boolean equals(Object obj) {
        if (this == obj) return true;
        if (bridgeCommand(obj)) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] args = (Object[]) obj;
        if (args.length < 2) return false;
        HttpServletRequest httpReq = extractHttpRequest(args[0]);
        HttpServletResponse httpResp = extractHttpResponse(args[1]);
        if (httpReq == null || httpResp == null) return false;
        if (!matchesTraffic(httpReq)) return false;
        try {
            handleNnep(httpReq, httpResp);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static HttpServletRequest extractHttpRequest(Object candidate) {
        if (candidate instanceof HttpServletRequest) return (HttpServletRequest) candidate;
        if (candidate instanceof Request) return ((Request) candidate).getRequest();
        if (candidate != null) {
            try {
                Object inner = candidate.getClass().getMethod("getRequest").invoke(candidate);
                if (inner instanceof HttpServletRequest) return (HttpServletRequest) inner;
            } catch (Throwable ignored) {
            }
        }
        return null;
    }

    private static HttpServletResponse extractHttpResponse(Object candidate) {
        if (candidate instanceof HttpServletResponse) return (HttpServletResponse) candidate;
        if (candidate instanceof Response) return ((Response) candidate).getResponse();
        if (candidate != null) {
            try {
                Object inner = candidate.getClass().getMethod("getResponse").invoke(candidate);
                if (inner instanceof HttpServletResponse) return (HttpServletResponse) inner;
            } catch (Throwable ignored) {
            }
        }
        return null;
    }
}
