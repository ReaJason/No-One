package com.noone.javagen.adapter;

import org.eclipse.jetty.server.Connector;
import org.eclipse.jetty.server.HttpConfiguration;
import org.eclipse.jetty.server.Request;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;

public class NoOneJettyCustomizerAdapter extends NoOneAdapterBase implements HttpConfiguration.Customizer {

    public NoOneJettyCustomizerAdapter() {
        super();
    }

    @Override
    public void customize(Connector connector, HttpConfiguration channelConfig, Request request) {
        if (!(request instanceof HttpServletRequest)) {
            return;
        }
        HttpServletRequest httpReq = (HttpServletRequest) request;
        HttpServletResponse httpResp = request.getResponse();
        if (!matchesTraffic(httpReq)) {
            return;
        }
        try {
            handleNnep(httpReq, httpResp);
        } catch (IOException ignored) {
        } finally {
            request.setHandled(true);
        }
    }
}
