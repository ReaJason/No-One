package com.noone.javagen.adapter;

import javax.servlet.DispatcherType;
import javax.servlet.Filter;
import javax.servlet.FilterChain;
import javax.servlet.FilterConfig;
import javax.servlet.FilterRegistration;
import javax.servlet.ServletContext;
import javax.servlet.ServletContextEvent;
import javax.servlet.ServletContextListener;
import javax.servlet.ServletException;
import javax.servlet.ServletRequest;
import javax.servlet.ServletRequestEvent;
import javax.servlet.ServletRequestListener;
import javax.servlet.ServletResponse;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.IOException;
import java.util.EnumSet;

/**
 * A request listener cannot stop the subsequent servlet dispatch. Register the
 * request boundary during context initialization, where the Servlet API permits
 * adding a filter, instead of relying on response closure to cancel dispatch.
 */
public class NoOneListenerAdapter extends NoOneAdapterBase
        implements ServletContextListener, ServletRequestListener, Filter {

    public NoOneListenerAdapter() {
        super();
    }

    // The upstream ListenerBuilderModifier replaces this hook even though the
    // request boundary now uses the response passed to Filter.doFilter.
    private Object getResponseFromRequest(Object request) {
        return null;
    }

    @Override
    public void contextInitialized(ServletContextEvent sce) {
        ServletContext context = sce.getServletContext();
        FilterRegistration.Dynamic registration = context.addFilter(getClass().getName(), this);
        if (registration == null) {
            throw new IllegalStateException("Unable to register NNEP request filter");
        }
        registration.addMappingForUrlPatterns(
                EnumSet.of(DispatcherType.REQUEST, DispatcherType.FORWARD, DispatcherType.INCLUDE, DispatcherType.ASYNC),
                false, "/*");
    }

    @Override
    public void contextDestroyed(ServletContextEvent sce) {
        connector = null;
    }

    @Override
    public void requestInitialized(ServletRequestEvent sre) {
        // The dynamic filter owns the request; do not read or close it here.
    }

    @Override
    public void requestDestroyed(ServletRequestEvent sre) {
    }

    @Override
    public void init(FilterConfig filterConfig) {
    }

    @Override
    public void doFilter(ServletRequest req, ServletResponse resp, FilterChain chain)
            throws IOException, ServletException {
        if (!(req instanceof HttpServletRequest) || !(resp instanceof HttpServletResponse)) {
            chain.doFilter(req, resp);
            return;
        }
        HttpServletRequest httpReq = (HttpServletRequest) req;
        HttpServletResponse httpResp = (HttpServletResponse) resp;
        if (!matchesTraffic(httpReq)) {
            chain.doFilter(req, resp);
            return;
        }
        handleNnep(httpReq, httpResp);
    }

    @Override
    public void destroy() {
        connector = null;
    }
}
