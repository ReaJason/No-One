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
}
