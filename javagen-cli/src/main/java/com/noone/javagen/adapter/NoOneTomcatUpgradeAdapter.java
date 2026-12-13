package com.noone.javagen.adapter;

import org.apache.catalina.connector.Request;
import org.apache.catalina.connector.Response;
import org.apache.coyote.Adapter;
import org.apache.coyote.Processor;
import org.apache.coyote.UpgradeProtocol;
import org.apache.coyote.http11.upgrade.InternalHttpUpgradeHandler;
import org.apache.tomcat.util.net.SocketWrapperBase;

import javax.servlet.http.HttpServletResponse;
import java.io.IOException;
import java.lang.reflect.Field;
import java.lang.reflect.Method;

public class NoOneTomcatUpgradeAdapter extends NoOneAdapterBase implements UpgradeProtocol {

    public NoOneTomcatUpgradeAdapter() {
        super();
    }

    @Override
    public boolean accept(org.apache.coyote.Request req) {
        Request request;
        Response response;
        try {
            request = resolveRequest(req);
            response = request.getResponse();
        } catch (Throwable ignored) {
            return false;
        }
        if (response == null || !matchesTraffic(request)) {
            return false;
        }
        try {
            handleNnep(request, response);
        } catch (IOException ignored) {
        }
        return true;
    }

    private static Request resolveRequest(org.apache.coyote.Request req) throws Exception {
        Object note = req.getNote(1);
        if (note instanceof Request) {
            return (Request) note;
        }
        Object hook = getFieldValue(req, "hook");
        Object adapter = getFieldValue(hook, "adapter");
        Object connector = getFieldValue(adapter, "connector");
        Object coyoteResponse = req.getClass().getMethod("getResponse").invoke(req);
        Class<?> coyoteResponseClass = Class.forName("org.apache.coyote.Response");
        Request request;
        Response response;
        try {
            request = (Request) connector.getClass().getMethod("createRequest").invoke(connector);
            request.getClass().getMethod("setCoyoteRequest", org.apache.coyote.Request.class).invoke(request, req);
            response = (Response) connector.getClass().getMethod("createResponse").invoke(connector);
            response.getClass().getMethod("setCoyoteResponse", coyoteResponseClass).invoke(response, coyoteResponse);
        } catch (NoSuchMethodException e) {
            request = (Request) connector.getClass().getMethod("createRequest", org.apache.coyote.Request.class)
                    .invoke(connector, req);
            response = (Response) connector.getClass().getMethod("createResponse", coyoteResponseClass)
                    .invoke(connector, coyoteResponse);
        }
        request.getClass().getMethod("setResponse", response.getClass()).invoke(request, response);
        response.getClass().getMethod("setRequest", request.getClass()).invoke(response, request);
        Object parameters = req.getClass().getMethod("getParameters").invoke(req);
        Object uriCharset = connector.getClass().getMethod("getURICharset").invoke(connector);
        Method setQueryStringCharset = parameters.getClass()
                .getMethod("setQueryStringCharset", Class.forName("java.nio.charset.Charset"));
        setQueryStringCharset.invoke(parameters, uriCharset);
        req.setNote(1, request);
        coyoteResponse.getClass().getMethod("setNote", int.class, Object.class).invoke(coyoteResponse, 1, response);
        return request;
    }

    private static Object getFieldValue(Object obj, String name) throws Exception {
        Class<?> clazz = obj.getClass();
        while (clazz != null && clazz != Object.class) {
            try {
                Field field = clazz.getDeclaredField(name);
                field.setAccessible(true);
                return field.get(obj);
            } catch (NoSuchFieldException e) {
                clazz = clazz.getSuperclass();
            }
        }
        throw new NoSuchFieldException(name);
    }

    @Override
    public String getHttpUpgradeName(boolean isSSLEnabled) {
        return "";
    }

    @Override
    public byte[] getAlpnIdentifier() {
        return new byte[0];
    }

    @Override
    public String getAlpnName() {
        return "";
    }

    @Override
    public Processor getProcessor(SocketWrapperBase<?> socketWrapper, Adapter adapter) {
        return null;
    }

    @Override
    public InternalHttpUpgradeHandler getInternalUpgradeHandler(
            SocketWrapperBase<?> socketWrapper, Adapter adapter, org.apache.coyote.Request request) {
        return null;
    }

    public InternalHttpUpgradeHandler getInternalUpgradeHandler(Adapter adapter, org.apache.coyote.Request request) {
        return null;
    }
}
